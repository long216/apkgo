//go:build windows

package main

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"golang.org/x/image/draw"
	"image"
	"image/png"
)

//go:embed build/appicon.png
var trayPNG []byte

func windowsTrayIcon() ([]byte, error) {
	source, err := png.Decode(bytes.NewReader(trayPNG))
	if err != nil {
		return nil, err
	}
	target := image.NewRGBA(image.Rect(0, 0, 32, 32))
	draw.CatmullRom.Scale(target, target.Bounds(), source, source.Bounds(), draw.Over, nil)
	var pngBody bytes.Buffer
	if err := png.Encode(&pngBody, target); err != nil {
		return nil, err
	}
	header := make([]byte, 22)
	binary.LittleEndian.PutUint16(header[2:], 1)
	binary.LittleEndian.PutUint16(header[4:], 1)
	header[6], header[7] = 32, 32
	binary.LittleEndian.PutUint16(header[10:], 1)
	binary.LittleEndian.PutUint16(header[12:], 32)
	binary.LittleEndian.PutUint32(header[14:], uint32(pngBody.Len()))
	binary.LittleEndian.PutUint32(header[18:], 22)
	return append(header, pngBody.Bytes()...), nil
}

func backgroundPlatformWindow(bool) bool { return false }
func showPlatformWindow() bool           { return false }

func startPlatformTray(_, _ func(), show, quit func(), ready func(bool)) func() {
	icon, err := windowsTrayIcon()
	if err != nil {
		ready(false)
		return func() {}
	}
	return startNativeWindowsTray(icon, show, quit, ready)
}
