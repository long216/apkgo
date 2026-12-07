//go:build darwin

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa
int shengshuTrayStart(void);
void shengshuTrayStop(void);
int shengshuWindowBackground(int minimisedOnly);
int shengshuWindowShow(void);
*/
import "C"

var macTrayClose, macTrayMinimise, macTrayShow, macTrayQuit func()

func startPlatformTray(markClose, minimise, show, quit func(), ready func(bool)) func() {
	macTrayClose, macTrayMinimise, macTrayShow, macTrayQuit = markClose, minimise, show, quit
	ready(C.shengshuTrayStart() != 0)
	return func() { ready(false); C.shengshuTrayStop() }
}

func backgroundPlatformWindow(minimisedOnly bool) bool {
	var only C.int
	if minimisedOnly {
		only = 1
	}
	return C.shengshuWindowBackground(only) != 0
}

func showPlatformWindow() bool { return C.shengshuWindowShow() != 0 }

//export shengshuTrayAction
func shengshuTrayAction(action C.int) {
	switch action {
	case 0:
		macTrayClose()
	case 1:
		go macTrayShow()
	case 2:
		go macTrayQuit()
	case 3:
		go macTrayMinimise()
	}
}
