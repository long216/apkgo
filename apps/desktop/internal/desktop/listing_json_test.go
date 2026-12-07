package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListingJSONResolvesLocalImagesAndOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "listing.json")
	body := `{"brief":" 简介 ","description":" 正文 ","icon":"assets/icon.png","screenshots":["assets/1.png"],"stores":{"huawei.company":{"icon":"assets/other.png"}}}`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	ls, err := ImportListingJSON(path)
	if err != nil {
		t.Fatal(err)
	}
	if ls.Brief != "简介" || ls.Description != "正文" || ls.Icon != filepath.Join(filepath.Dir(path), "assets/icon.png") || ls.Stores["huawei.company"].Icon != filepath.Join(filepath.Dir(path), "assets/other.png") {
		t.Fatal(ls)
	}
}

func TestListingJSONRejectsYAMLUnknownFieldsAndRemoteImages(t *testing.T) {
	for _, body := range []string{`brief: 简介`, `null`, `{"description_file":"secret.txt"}`, `{"icon":"https://example.invalid/icon.png"}`, `{"stores":{"bad/name":{}}}`, `{} {}`} {
		path := filepath.Join(t.TempDir(), "listing.json")
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := ImportListingJSON(path); err == nil {
			t.Fatal("accepted invalid listing", body)
		}
	}
	path := filepath.Join(t.TempDir(), "listing.yaml")
	if err := os.WriteFile(path, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportListingJSON(path); err == nil {
		t.Fatal("accepted YAML extension")
	}
}
