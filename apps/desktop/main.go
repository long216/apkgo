package main

import (
	"apkgo-desktop/internal/desktop"
	"embed"
	"fmt"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

//go:embed all:frontend/dist
var assets embed.FS

const desktopProductName = "APKGo Desktop"

func main() {
	if len(os.Args) == 2 && os.Args[1] == desktop.PublishWorkerArgument {
		if desktop.RunPublishWorker(os.Stdin, os.Stdout) != nil {
			fmt.Fprintln(os.Stderr, "本地发布进程失败")
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == desktop.ReadWorkerArgument {
		if desktop.RunReadWorker(os.Stdin, os.Stdout) != nil {
			fmt.Fprintln(os.Stderr, "本地资料查询失败")
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == desktop.AuditWorkerArgument {
		if err := desktop.RunAuditWorker(os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "本地审核查询失败")
			os.Exit(1)
		}
		return
	}
	app := &App{}
	title, instanceID := desktopProductName+" · 应用发布", "apkgo-desktop-local-workspace"
	if os.Getenv("APKGO_DESKTOP_DEMO") == "1" {
		title, instanceID = desktopProductName+" · 演示模式（不真实上传）", instanceID+"-demo"
	}
	err := wails.Run(&options.App{Title: title, Width: 1280, Height: 850, MinWidth: 1000, MinHeight: 700, AssetServer: &assetserver.Options{Assets: assets}, OnStartup: app.startup, OnDomReady: app.domReady, OnShutdown: app.shutdown, OnBeforeClose: app.beforeClose, Bind: []interface{}{app}, SingleInstanceLock: &options.SingleInstanceLock{UniqueId: instanceID, OnSecondInstanceLaunch: func(options.SecondInstanceData) {
		app.showWindow()
	}}})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
}
