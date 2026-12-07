package main

import (
	"reflect"
	"testing"

	"apkgo-desktop/internal/desktop"
)

func TestIndependentAuditCreationRemoved(t *testing.T) {
	for _, typ := range []reflect.Type{reflect.TypeOf(&App{}), reflect.TypeOf(&desktop.Service{})} {
		if _, found := typ.MethodByName("StartAudit"); found {
			t.Fatalf("%s still exposes independent audit creation", typ)
		}
	}
	for _, name := range []string{"RefreshAudit", "SetAuditWatching"} {
		if _, found := reflect.TypeOf(&desktop.Service{}).MethodByName(name); !found {
			t.Fatalf("publication audit operation %s removed", name)
		}
	}
}

func TestCloseToTrayDecision(t *testing.T) {
	for mask := 0; mask < 16; mask++ {
		closeWindow, exit, enabled, ready := mask&1 != 0, mask&2 != 0, mask&4 != 0, mask&8 != 0
		want := closeWindow && !exit && enabled && ready
		if shouldHideWindow(closeWindow, exit, enabled, ready) != want {
			t.Fatalf("incorrect close decision for %04b", mask)
		}
	}
}

func TestNativeConfirmation(t *testing.T) {
	for _, platform := range []string{"darwin", "windows"} {
		options := confirmationOptions(platform, "测试确认")
		if options.Message != "测试确认" {
			t.Fatal("message lost")
		}
		accept, cancel := "继续", "取消"
		if platform == "windows" {
			accept, cancel = "Yes", "No"
		}
		if options.DefaultButton != cancel || options.CancelButton != cancel {
			t.Fatal("unsafe default")
		}
		if !confirmationAccepted(platform, accept) || confirmationAccepted(platform, cancel) || confirmationAccepted(platform, "") {
			t.Fatal("wrong decision")
		}
	}
}

func TestCloseDialogPlatformResponses(t *testing.T) {
	for _, tc := range []struct {
		platform, response string
		cancel             bool
	}{
		{"windows", "Yes", true}, {"windows", "No", false}, {"windows", "Cancel", false},
		{"darwin", "取消任务并退出", true}, {"darwin", "继续等待", false}, {"darwin", "", false},
	} {
		if shouldCancelOnClose(tc.platform, tc.response) != tc.cancel {
			t.Fatalf("unexpected close decision: %+v", tc)
		}
	}
	options := closeDialogOptions("windows")
	if options.DefaultButton != "No" || options.CancelButton != "No" {
		t.Fatal("Windows close dialog must default to waiting")
	}
}
