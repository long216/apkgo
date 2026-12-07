package desktop

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
)

func aabTestBytes(tag protowire.Number, value []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(nil, tag, protowire.BytesType), value)
}
func aabTestNumber(tag protowire.Number, value uint64) []byte {
	return protowire.AppendVarint(protowire.AppendTag(nil, tag, protowire.VarintType), value)
}
func aabTestAttr(namespace, name, value string, item []byte) []byte {
	attr := aabTestBytes(1, []byte(namespace))
	attr = append(attr, aabTestBytes(2, []byte(name))...)
	attr = append(attr, aabTestBytes(3, []byte(value))...)
	if item != nil {
		attr = append(attr, aabTestBytes(6, item)...)
	}
	return aabTestBytes(4, attr)
}
func aabTestManifest(pkg string, compiled bool) []byte {
	element := aabTestBytes(3, []byte("manifest"))
	element = append(element, aabTestAttr("", "package", pkg, nil)...)
	var nameItem, codeItem []byte
	name, code := "2.3.4", "42"
	if compiled {
		name, code = "", ""
		nameItem = aabTestBytes(2, aabTestBytes(1, []byte("2.3.4")))
		codeItem = aabTestBytes(7, aabTestNumber(6, 42))
	}
	element = append(element, aabTestAttr(androidNamespace, "versionName", name, nameItem)...)
	element = append(element, aabTestAttr(androidNamespace, "versionCode", code, codeItem)...)
	// A feature module/child is not a source for the base package name.
	element = append(element, aabTestBytes(5, aabTestBytes(1, []byte("ignored child")))...)
	return aabTestBytes(1, element)
}
func writeAABFixture(t *testing.T, path string, manifest []byte) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(aabManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(manifest); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestAABReadsBasePackageAndLiteralOrCompiledVersions(t *testing.T) {
	s, _, _ := fixture(t)
	for _, compiled := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "release.AAB")
		manifest := append(aabTestManifest("com.example.overseas", compiled), aabTestNumber(100, 7)...)
		writeAABFixture(t, path, manifest)
		parsed, err := s.ParsePackage(path)
		if err != nil || parsed.MetadataWarning != "" || parsed.Info.PackageName != "com.example.overseas" || parsed.Info.VersionName != "2.3.4" || parsed.Info.VersionCode != 42 || parsed.Info.Platform != "android" {
			t.Fatal(parsed, err)
		}
		if err := s.validatePackage(PackageInput{Path: path, PackageName: "com.wrong"}, nil); err == nil || !strings.Contains(err.Error(), "不一致") {
			t.Fatal("AAB package mismatch accepted", err)
		}
		if err := s.validatePackage(PackageInput{Path: path, PackageName: "com.example.overseas"}, []Channel{{Store: "huawei"}}); err == nil {
			t.Fatal("non-AAB store accepted bundle")
		}
	}
}

func TestAABUnsupportedManifestOffersExplicitManualFallback(t *testing.T) {
	s, _, _ := fixture(t)
	path := filepath.Join(t.TempDir(), "release.aab")
	writeAABFixture(t, path, []byte("unsupported XML encoding"))
	parsed, err := s.ParsePackage(path)
	if err != nil || parsed.MetadataWarning == "" || parsed.Info.PackageName != "" || parsed.Info.VersionCode != 0 {
		t.Fatal(parsed, err)
	}
	if err := s.validatePackage(PackageInput{Path: path, PackageName: ""}, nil); err == nil {
		t.Fatal("missing fallback package accepted")
	}
	if err := s.validatePackage(PackageInput{Path: path, PackageName: "com.example.manual"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.validatePackage(PackageInput{Path: path, PackageName: "bad package"}, nil); err == nil {
		t.Fatal("invalid fallback package accepted")
	}
}

func TestAABRejectsBrokenArchiveMissingDuplicateOrOversizeManifest(t *testing.T) {
	s, _, _ := fixture(t)
	for _, names := range [][]string{nil, {"other/manifest.xml"}, {aabManifestPath, aabManifestPath}, {aabManifestPath}} {
		path := filepath.Join(t.TempDir(), "release.aab")
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, name := range names {
			w, err := zw.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			data := aabTestManifest("com.example", false)
			if len(names) == 1 && name == aabManifestPath {
				data = bytes.Repeat([]byte{0}, aabManifestLimit+1)
			}
			if _, err := w.Write(data); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		data := buf.Bytes()
		if names == nil {
			data = []byte("not an archive")
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ParsePackage(path); err == nil {
			t.Fatal("invalid AAB accepted", names)
		}
	}
}

func TestAABIgnoresResourceReferencesAndNamespaceSpoofedVersions(t *testing.T) {
	element := aabTestBytes(3, []byte("manifest"))
	element = append(element, aabTestAttr("", "package", "com.example", nil)...)
	element = append(element, aabTestAttr(androidNamespace, "versionName", "@string/version", aabTestBytes(1, aabTestNumber(2, 0x7f010001)))...)
	element = append(element, aabTestAttr("", "versionCode", "999", nil)...)
	parsed, err := aabManifestInfo(aabTestBytes(1, element))
	if err != nil || parsed.VersionName != "" || parsed.VersionCode != 0 {
		t.Fatal(parsed, err)
	}
	if _, err := aabManifestInfo([]byte{0xff}); err == nil {
		t.Fatal("truncated protobuf accepted")
	}
}

func TestAABPreflightSavesSeparatePackageNamesAndChecksMismatch(t *testing.T) {
	s, _, req := fixture(t)
	engine := &fakeEngine{}
	s.engine = engine
	id, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	pre := waitJob(t, s, id)
	if pre.State != "succeeded" || pre.Attempts[0].VersionCode != 42 || pre.Attempts[1].VersionName != "2.3.4" {
		t.Fatal(pre)
	}
	for _, call := range engine.calls {
		if got := call.Config.Stores[call.Stores[0]]["package_name"]; got != req.Packages[map[string]string{"desktopcn": "domestic", "desktopglobal": "overseas"}[call.Stores[0]]].PackageName {
			t.Fatal("wrong AAB package passed to store", got)
		}
	}
	pkg := req.Packages["overseas"]
	pkg.PackageName = "com.wrong"
	req.Packages["overseas"] = pkg
	id, err = s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, s, id); j.State != "partial_failed" || !strings.Contains(j.Attempts[1].Error, "不一致") {
		t.Fatal("mismatched overseas AAB was not rejected", j)
	}
}
