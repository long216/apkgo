package apk

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteAdaptiveLauncherIconPNG(t *testing.T) {
	// The launcher points only to adaptive XML with a color background and
	// a bitmap foreground. The bitmap has a red border outside the viewport.
	r, size := openAt(t, filepath.Join("testdata", "adaptive-icon.apk"))
	dest := filepath.Join(t.TempDir(), "icon.png")
	if err := WriteLauncherIconPNG(r, size, dest); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	icon, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	if got := icon.Bounds(); got != image.Rect(0, 0, 512, 512) {
		t.Fatalf("PNG bounds = %v", got)
	}
	for _, check := range []struct {
		point image.Point
		want  color.NRGBA
	}{
		{image.Pt(0, 0), color.NRGBA{R: 34, G: 68, B: 102, A: 255}},
		{image.Pt(256, 256), color.NRGBA{R: 20, G: 80, B: 150, A: 255}},
	} {
		if got := color.NRGBAModel.Convert(icon.At(check.point.X, check.point.Y)); got != check.want {
			t.Errorf("pixel %v = %v, want %v", check.point, got, check.want)
		}
	}
}
