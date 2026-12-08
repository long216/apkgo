package apk

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"image"
	"image/color"
	"io"
	"strings"

	"github.com/shogo82148/androidbinary"
	"golang.org/x/image/draw"
)

const (
	adaptiveIconSize = 512
	maxIconFileSize  = 16 << 20
)

func adaptiveLauncherIcon(r io.ReaderAt, size int64, path string) (image.Image, error) {
	z, err := zip.NewReader(r, size)
	if err != nil {
		return nil, err
	}
	data, err := readIconEntry(z, path, 1<<20)
	if err != nil {
		return nil, err
	}
	background, foreground, err := adaptiveDrawables(data)
	if err != nil {
		return nil, err
	}
	resources, err := readIconEntry(z, "resources.arsc", 64<<20)
	if err != nil {
		return nil, err
	}
	table, err := androidbinary.NewTableFile(bytes.NewReader(resources))
	if err != nil {
		return nil, fmt.Errorf("read adaptive icon resources: %w", err)
	}

	icon := image.NewNRGBA(image.Rect(0, 0, adaptiveIconSize, adaptiveIconSize))
	for _, layer := range []struct {
		name  string
		value string
	}{{"background", background}, {"foreground", foreground}} {
		img, err := adaptiveLayer(z, table, layer.value)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", layer.name, err)
		}
		if fill, ok := img.(*image.Uniform); ok {
			draw.Draw(icon, icon.Bounds(), fill, image.Point{}, draw.Over)
			continue
		}
		// Android adaptive layers have a 108dp canvas and 18dp of extra
		// content on each side. Export the square viewport without a launcher mask.
		bounds := img.Bounds()
		inset := image.Pt(bounds.Dx()/6, bounds.Dy()/6)
		bounds = image.Rectangle{Min: bounds.Min.Add(inset), Max: bounds.Max.Sub(inset)}
		draw.CatmullRom.Scale(icon, icon.Bounds(), img, bounds, draw.Over, nil)
	}
	return icon, nil
}

func readIconEntry(z *zip.Reader, path string, limit int64) ([]byte, error) {
	f, err := z.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(data)) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", path, limit)
	}
	return data, err
}

func adaptiveLayer(z *zip.Reader, table *androidbinary.TableFile, value string) (image.Image, error) {
	id, err := androidbinary.ParseResID(value)
	if err != nil {
		return nil, fmt.Errorf("expected adaptive drawable resource reference: %w", err)
	}
	config := &androidbinary.ResTableConfig{Density: iconDensities[0]}
	resolved, err := table.GetResource(id, config)
	if err != nil {
		return nil, err
	}
	switch v := resolved.(type) {
	case string:
		if strings.HasSuffix(v, ".xml") {
			return nil, fmt.Errorf("adaptive drawable %s requires XML rendering; expected a bitmap or solid color", v)
		}
		data, err := readIconEntry(z, v, maxIconFileSize)
		if err != nil {
			return nil, err
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("decode bitmap %s: %w", v, err)
		}
		if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 4096 || cfg.Height > 4096 {
			return nil, fmt.Errorf("unsupported adaptive bitmap size %dx%d", cfg.Width, cfg.Height)
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		return img, err
	case uint32:
		// The table reader exposes colors and resource aliases as uint32. Do
		// not paint an unresolved alias to another drawable as an ARGB color.
		if ref := androidbinary.ResID(v); ref.Package() == id.Package() || ref.Package() == 1 {
			if _, err := table.GetResource(ref, config); err == nil {
				return nil, fmt.Errorf("adaptive drawable alias %s is unsupported", ref)
			}
		}
		return solidIconColor(v), nil
	default:
		return nil, fmt.Errorf("unsupported adaptive drawable %s (%T)", id, resolved)
	}
}

func solidIconColor(argb uint32) image.Image {
	return image.NewUniform(color.NRGBA{R: uint8(argb >> 16), G: uint8(argb >> 8), B: uint8(argb), A: uint8(argb >> 24)})
}

func adaptiveDrawables(data []byte) (string, string, error) {
	// Reject truncated or non-advancing chunks before calling the binary XML reader.
	const headerSize = 8
	if len(data) < headerSize || binary.LittleEndian.Uint16(data) != uint16(androidbinary.ResXMLChunkType) ||
		int(binary.LittleEndian.Uint32(data[4:])) != len(data) {
		return "", "", fmt.Errorf("invalid adaptive icon XML header")
	}
	first := int(binary.LittleEndian.Uint16(data[2:]))
	if first < headerSize || first > len(data) {
		return "", "", fmt.Errorf("invalid adaptive icon XML header size")
	}
	for offset := first; offset < len(data); {
		chunk := data[offset:]
		if len(chunk) < headerSize {
			return "", "", fmt.Errorf("truncated adaptive icon XML chunk")
		}
		kindHeader := int(binary.LittleEndian.Uint16(chunk[2:]))
		size := int(binary.LittleEndian.Uint32(chunk[4:]))
		if kindHeader < headerSize || size < kindHeader || size > len(chunk) {
			return "", "", fmt.Errorf("invalid adaptive icon XML chunk size")
		}
		offset += size
	}

	file, err := androidbinary.NewXMLFile(bytes.NewReader(data))
	if err != nil {
		return "", "", err
	}
	type layer struct {
		Drawable string `xml:"http://schemas.android.com/apk/res/android drawable,attr"`
	}
	var adaptive struct {
		XMLName    xml.Name `xml:"adaptive-icon"`
		Background layer    `xml:"background"`
		Foreground layer    `xml:"foreground"`
	}
	if err := file.Decode(&adaptive, nil, nil); err != nil {
		return "", "", err
	}
	return adaptive.Background.Drawable, adaptive.Foreground.Drawable, nil
}
