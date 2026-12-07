//go:build !darwin && !windows

package main

func backgroundPlatformWindow(bool) bool { return false }
func showPlatformWindow() bool           { return false }

func startPlatformTray(_, _, _, _ func(), ready func(bool)) func() {
	ready(false)
	return func() {}
}
