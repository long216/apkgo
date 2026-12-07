package desktop

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImagePreviewIsBoundedLocalThumbnail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "image.png")
	img := image.NewRGBA(image.Rect(0, 0, 1024, 512))
	img.Set(0, 0, color.White)
	var source bytes.Buffer
	if err := png.Encode(&source, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, source.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	preview, err := ImagePreview(path)
	if err != nil {
		t.Fatal(err)
	}
	body, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(preview, "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil || config.Width != 256 || config.Height != 128 {
		t.Fatalf("unexpected preview: %+v, %v", config, err)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(after, source.Bytes()) {
		t.Fatal("preview modified original image")
	}
}

func TestImagePreviewRejectsURLsCredentialsAndOversizedFiles(t *testing.T) {
	for _, path := range []string{"https://example.invalid/image.png", "file:///tmp/image.png", "relative.png"} {
		if _, err := ImagePreview(path); err == nil {
			t.Fatal("accepted non-local path", path)
		}
	}
	dir := t.TempDir()
	for _, name := range []string{"credentials.json", "fake.png"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("SECRET_CONTENT"), 0600); err != nil {
			t.Fatal(err)
		}
		data, err := ImagePreview(path)
		if err == nil || data != "" || strings.Contains(err.Error(), "SECRET_CONTENT") {
			t.Fatal("exposed invalid file body")
		}
	}
	large := filepath.Join(dir, "large.png")
	file, err := os.Create(large)
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Truncate(21 << 20); err != nil {
		t.Fatal(err)
	}
	file.Close()
	if _, err = ImagePreview(large); err == nil {
		t.Fatal("accepted oversized preview")
	}
}

func TestProfileSummaryIncludesAccountsButNeverCredentials(t *testing.T) {
	s, profile, _ := fixture(t)
	summaries, err := s.ListProfiles()
	if err != nil {
		t.Fatal(err)
	}
	if len(summaries) != 1 || len(summaries[0].Accounts) != len(profile.Channels) {
		t.Fatal("account summaries missing")
	}
	body, _ := json.Marshal(summaries)
	if strings.Contains(string(body), "credentials") || strings.Contains(string(body), "token") {
		t.Fatal("credentials in profile summaries")
	}
}
