package main

import (
	"context"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

func shouldHideWindow(windowClose, explicitExit, enabled, trayReady bool) bool {
	return windowClose && !explicitExit && enabled && trayReady
}

func (a *App) domReady(context.Context) {
	if a.service == nil || !a.trayStarted.CompareAndSwap(false, true) {
		return
	}
	a.trayStop = startPlatformTray(func() { a.windowClose.Store(true) }, a.minimised, a.showWindow, a.RequestQuit, func(ready bool) { a.trayReady.Store(ready) })
}

func (a *App) hideWindow() {
	if !backgroundPlatformWindow(false) {
		wruntime.WindowHide(a.ctx)
	}
}

func (a *App) minimised() {
	if a.ctx != nil && shouldHideWindow(true, a.exitRequested.Load(), a.closeToTray.Load(), a.trayReady.Load()) {
		// A delayed callback must not hide an already restored window.
		backgroundPlatformWindow(true)
	}
}

func (a *App) showWindow() {
	if a.ctx == nil {
		return
	}
	if showPlatformWindow() {
		return
	}
	wruntime.WindowShow(a.ctx)
	wruntime.WindowUnminimise(a.ctx)
}

// RequestQuit is an explicit exit, unlike closing the main window.
func (a *App) RequestQuit() {
	if a.ctx == nil {
		return
	}
	a.exitRequested.Store(true)
	wruntime.Quit(a.ctx)
}

func (a *App) TrayAvailable() bool { return a.trayReady.Load() }
