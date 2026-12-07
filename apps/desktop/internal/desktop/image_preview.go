package desktop

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

var previewSlots = make(chan struct{}, 1)

// ImagePreview 仅返回本地栅格图片的缩略图；不读取 URL、不暴露通用文件正文。
func ImagePreview(path string) (string, error) {
	previewSlots <- struct{}{}
	defer func() { <-previewSlots }()
	if !filepath.IsAbs(path) || strings.Contains(path, "://") {
		return "", fmt.Errorf("请选择本地图片")
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".png" && ext != ".jpg" && ext != ".jpeg" && ext != ".webp" {
		return "", fmt.Errorf("仅支持 PNG、JPEG、WebP 图片预览")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("图片不可读取")
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() > 20<<20 {
		return "", fmt.Errorf("预览只支持 20 MB 以内的普通图片文件")
	}
	body, err := io.ReadAll(io.LimitReader(file, (20<<20)+1))
	if err != nil || len(body) > 20<<20 {
		return "", fmt.Errorf("图片过大或不可读取")
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil || (format != "png" && format != "jpeg" && format != "webp") || config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > 32_000_000 {
		return "", fmt.Errorf("图片格式无效或尺寸过大，仍可由预检查校验原图")
	}
	src, _, err := image.Decode(bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("图片解码失败")
	}
	w, h := config.Width, config.Height
	if w > 256 || h > 256 {
		if w >= h {
			h = max(1, h*256/w)
			w = 256
		} else {
			w = max(1, w*256/h)
			h = 256
		}
	}
	thumbnail := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.ApproxBiLinear.Scale(thumbnail, thumbnail.Bounds(), src, src.Bounds(), draw.Src, nil)
	var encoded bytes.Buffer
	if err = png.Encode(&encoded, thumbnail); err != nil {
		return "", fmt.Errorf("生成预览失败")
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(encoded.Bytes()), nil
}
