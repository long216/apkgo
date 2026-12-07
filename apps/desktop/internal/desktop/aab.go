package desktop

import (
	"archive/zip"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/KevinGong2013/apkgo/v4/pkg/apk"
	"google.golang.org/protobuf/encoding/protowire"
)

const aabManifestPath = "base/manifest/AndroidManifest.xml"
const aabManifestLimit = 8 << 20
const androidNamespace = "http://schemas.android.com/apk/res/android"

var packagePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)+$`)

// AAB uses AAPT2's protobuf XML, not APK binary XML. Only the base manifest
// is read; no archive extraction, Java runtime or Android SDK is needed.
// Field numbers follow AOSP tools/aapt2/Resources.proto (XmlNode, XmlElement,
// XmlAttribute, Item, String, Primitive). Unknown fields are skipped.
func parseAAB(path string, size int64) (PackageInfo, error) {
	result := PackageInfo{Kind: "aab", Info: &apk.Info{Platform: "android"}, ABIs: []string{}, SizeBytes: size}
	zr, err := zip.OpenReader(path)
	if err != nil {
		return result, fmt.Errorf("AAB 不是有效的 ZIP 安装包，请重新选择")
	}
	defer zr.Close()
	var manifest *zip.File
	for _, f := range zr.File {
		if f.Name != aabManifestPath {
			continue
		}
		if manifest != nil {
			return result, fmt.Errorf("AAB 包含重复的基础清单，请重新构建")
		}
		manifest = f
	}
	if manifest == nil {
		return result, fmt.Errorf("AAB 缺少基础清单，请重新选择")
	}
	if manifest.UncompressedSize64 > aabManifestLimit {
		return result, fmt.Errorf("AAB 基础清单过大，无法安全读取")
	}
	r, err := manifest.Open()
	if err != nil {
		return result, fmt.Errorf("无法打开 AAB 基础清单")
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, aabManifestLimit+1))
	if err != nil || len(data) > aabManifestLimit {
		return result, fmt.Errorf("AAB 基础清单损坏或超过读取限制")
	}
	info, err := aabManifestInfo(data)
	if err != nil {
		// A readable archive with an unsupported manifest encoding still permits
		// an explicit manual package name. Never guess from the filename/history.
		result.MetadataWarning = "AAB 清单格式无法解析，请手动填写包名；版本信息由商店读取。"
		return result, nil
	}
	result.Info = info
	return result, nil
}

type aabField struct {
	typ    protowire.Type
	data   []byte
	number uint64
}
type aabMessage map[protowire.Number][]aabField

func readAABMessage(data []byte) (aabMessage, error) {
	fields := aabMessage{}
	for count := 0; len(data) > 0; count++ {
		if count >= 65536 {
			return nil, fmt.Errorf("too many protobuf fields")
		}
		num, typ, n := protowire.ConsumeTag(data)
		if n < 0 || num <= 0 {
			return nil, fmt.Errorf("invalid protobuf tag")
		}
		data = data[n:]
		field := aabField{typ: typ}
		switch typ {
		case protowire.BytesType:
			field.data, n = protowire.ConsumeBytes(data)
		case protowire.VarintType:
			field.number, n = protowire.ConsumeVarint(data)
		case protowire.Fixed32Type, protowire.Fixed64Type:
			n = protowire.ConsumeFieldValue(num, typ, data)
		default:
			return nil, fmt.Errorf("unsupported protobuf wire type")
		}
		if n < 0 {
			return nil, fmt.Errorf("truncated protobuf field")
		}
		fields[num] = append(fields[num], field)
		data = data[n:]
	}
	return fields, nil
}

func (m aabMessage) bytes(num protowire.Number) []byte {
	fields := m[num]
	if len(fields) == 0 || fields[len(fields)-1].typ != protowire.BytesType {
		return nil
	}
	return fields[len(fields)-1].data
}
func (m aabMessage) text(num protowire.Number) string {
	b := m.bytes(num)
	if !utf8.Valid(b) {
		return ""
	}
	return string(b)
}

func aabAttributeText(attr aabMessage) string {
	if item, err := readAABMessage(attr.bytes(6)); err == nil {
		// A resource reference is not a literal version name.
		if len(item[1]) > 0 {
			return ""
		}
		for _, tag := range []protowire.Number{2, 3} {
			if str, err := readAABMessage(item.bytes(tag)); err == nil && len(item[tag]) > 0 {
				return str.text(1)
			}
		}
		if prim, err := readAABMessage(item.bytes(7)); err == nil {
			for _, tag := range []protowire.Number{6, 7} {
				if values := prim[tag]; len(values) > 0 && values[len(values)-1].typ == protowire.VarintType {
					return strconv.FormatUint(values[len(values)-1].number, 10)
				}
			}
		}
	}
	value := attr.text(3)
	if strings.HasPrefix(value, "@") || strings.HasPrefix(value, "?") {
		return ""
	}
	return value
}

func aabManifestInfo(data []byte) (*apk.Info, error) {
	node, err := readAABMessage(data)
	if err != nil {
		return nil, err
	}
	element, err := readAABMessage(node.bytes(1))
	if err != nil || element.text(3) != "manifest" || element.text(2) != "" {
		return nil, fmt.Errorf("missing manifest root")
	}
	info := &apk.Info{Platform: "android"}
	seen := map[string]bool{}
	for _, field := range element[4] {
		if field.typ != protowire.BytesType {
			return nil, fmt.Errorf("invalid attribute")
		}
		attr, err := readAABMessage(field.data)
		if err != nil {
			return nil, err
		}
		ns, name := attr.text(1), attr.text(2)
		key := ns + "/" + name
		if seen[key] {
			return nil, fmt.Errorf("duplicate attribute")
		}
		seen[key] = true
		value := aabAttributeText(attr)
		switch {
		case ns == "" && name == "package":
			info.PackageName = value
		case ns == androidNamespace && name == "versionName":
			info.VersionName = value
		case ns == androidNamespace && name == "versionCode":
			base := 10
			if strings.HasPrefix(value, "0x") || strings.HasPrefix(value, "0X") {
				base = 0
			}
			code, err := strconv.ParseInt(value, base, 64)
			if err == nil && code > 0 && code <= math.MaxInt32 {
				info.VersionCode = int32(code)
			}
		}
	}
	if !packagePattern.MatchString(info.PackageName) {
		return nil, fmt.Errorf("invalid or missing package name")
	}
	return info, nil
}
