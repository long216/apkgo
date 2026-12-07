//go:build windows

package main

import (
	"testing"
	"time"
	"unsafe"
)

func TestInvalidTrayIconNeverPermitsHiding(t *testing.T) {
	states := make(chan bool, 4)
	stop := startNativeWindowsTray(nil, func() {}, func() {}, func(ready bool) { states <- ready })
	defer stop()
	select {
	case ready := <-states:
		if ready {
			t.Fatal("failed tray was marked ready")
		}
	case <-time.After(time.Second):
		t.Fatal("failure not reported")
	}
}

func TestWindowsTrayNativeLayouts(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) == 8 {
		if unsafe.Sizeof(trayWindowClass{}) != 80 || unsafe.Sizeof(trayMessage{}) != 48 || unsafe.Sizeof(trayNotifyData{}) != 976 {
			t.Fatal("invalid Win64 ABI layout")
		}
	} else {
		if unsafe.Sizeof(trayWindowClass{}) != 48 || unsafe.Sizeof(trayMessage{}) != 32 || unsafe.Sizeof(trayNotifyData{}) != 956 {
			t.Fatal("invalid Win32 ABI layout")
		}
	}
}
