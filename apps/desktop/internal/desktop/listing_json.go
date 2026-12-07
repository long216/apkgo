package desktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/KevinGong2013/apkgo/v4/pkg/listing"
)

// ImportListingJSON reads desktop listing fields, never CLI YAML or description_file.
func ImportListingJSON(path string) (*listing.File, error) {
	if !strings.EqualFold(filepath.Ext(path), ".json") {
		return nil, fmt.Errorf("仅支持商店资料 JSON 文件")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("资料文件不可读取")
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		return nil, fmt.Errorf("请选择普通 JSON 文件")
	}
	body, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err != nil || len(body) > maxConfigBytes {
		return nil, fmt.Errorf("资料文件不可读取或超过 20 MB")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var result *listing.File
	var extra any
	if decoder.Decode(&result) != nil || result == nil || decoder.Decode(&extra) != io.EOF {
		return nil, fmt.Errorf("商店资料 JSON 格式无效或含未知字段")
	}
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return nil, fmt.Errorf("资料目录无效")
	}
	resolve := func(fields *listing.Fields) error {
		image := func(value string) (string, error) {
			if value == "" {
				return "", nil
			}
			if strings.Contains(value, "://") {
				return "", fmt.Errorf("商店资料只支持本地图片")
			}
			if !filepath.IsAbs(value) {
				value = filepath.Join(dir, value)
			}
			return value, nil
		}
		fields.Brief = strings.TrimSpace(fields.Brief)
		fields.Description = strings.TrimSpace(fields.Description)
		var err error
		if fields.Icon, err = image(fields.Icon); err != nil {
			return err
		}
		for i, value := range fields.Screenshots {
			if fields.Screenshots[i], err = image(value); err != nil {
				return err
			}
		}
		return nil
	}
	if err = resolve(&result.Fields); err != nil {
		return nil, err
	}
	for name, fields := range result.Stores {
		if !validAccountKey(name) {
			return nil, fmt.Errorf("商店资料账号标识无效")
		}
		if err = resolve(&fields); err != nil {
			return nil, err
		}
		result.Stores[name] = fields
	}
	return result, nil
}
