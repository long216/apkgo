package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"apkgo-desktop/internal/desktop"
	"github.com/KevinGong2013/apkgo/v4/pkg/listing"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

type App struct {
	ctx           context.Context
	service       *desktop.Service
	startupErr    error
	dir           string
	demo          bool
	closeToTray   atomic.Bool
	trayReady     atomic.Bool
	trayStarted   atomic.Bool
	windowClose   atomic.Bool
	exitRequested atomic.Bool
	quitApproved  atomic.Bool
	quitWaiting   atomic.Bool
	closeHandling atomic.Bool
	trayStop      func()
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	dir, err := os.UserConfigDir()
	if err == nil {
		a.demo = os.Getenv("APKGO_DESKTOP_DEMO") == "1"
		emit := func(name string, v any) { wruntime.EventsEmit(ctx, name, v) }
		if a.demo {
			a.dir = filepath.Join(dir, "apkgo-desktop-demo")
			a.service, err = desktop.NewDemoService(a.dir, os.Getenv("APKGO_DESKTOP_DEMO_REPOSITORY"), emit)
		} else {
			a.dir = filepath.Join(dir, "apkgo-desktop")
			a.service, err = desktop.NewService(a.dir, emit)
		}
	}
	a.startupErr = err
	if err == nil && a.service != nil {
		interval := 5 * time.Minute
		if a.demo {
			interval = 5 * time.Second
		}
		a.service.StartAuditMonitor(interval)
		settings, settingsErr := a.service.Settings()
		if settingsErr == nil {
			a.closeToTray.Store(settings.CloseToTray)
		}
	}
}
func (a *App) IsDemo() bool { return a.demo }
func (a *App) shutdown(context.Context) {
	if a.trayStop != nil {
		a.trayStop()
	}
	if a.service != nil {
		_ = a.service.Close()
	}
}
func (a *App) beforeClose(context.Context) bool {
	windowClose := runtime.GOOS != "darwin" || a.windowClose.Swap(false)
	if shouldHideWindow(windowClose, a.exitRequested.Load(), a.closeToTray.Load(), a.trayReady.Load()) {
		a.hideWindow()
		return true
	}
	if a.quitApproved.Load() {
		return !a.confirmUnsavedExit()
	}
	if a.quitWaiting.Load() {
		return true
	}
	if !a.closeHandling.CompareAndSwap(false, true) {
		return true
	}
	defer a.closeHandling.Store(false)
	if a.service == nil || !a.service.Active() {
		return !a.confirmUnsavedExit()
	}
	a.showWindow()
	result, err := wruntime.MessageDialog(a.ctx, closeDialogOptions(runtime.GOOS))
	if err == nil && shouldCancelOnClose(runtime.GOOS, result) {
		a.quitWaiting.Store(true)
		a.service.CancelActive()
		go func() { a.service.Wait(); a.quitApproved.Store(true); wruntime.Quit(a.ctx) }()
	} else {
		a.exitRequested.Store(false)
	}
	return true
}

func (a *App) confirmUnsavedExit() bool {
	if a.service == nil || a.service.FlushPendingWrites() == nil {
		return true
	}
	a.showWindow()
	accepted, err := a.Confirm("任务记录仍未保存，退出可能丢失部分已提交结果。请先恢复磁盘空间或目录权限，并在商店核对结果。仍然退出吗？")
	if err != nil || !accepted {
		a.exitRequested.Store(false)
		a.quitApproved.Store(false)
		a.quitWaiting.Store(false)
		return false
	}
	return true
}
func closeDialogOptions(platform string) wruntime.MessageDialogOptions {
	options := wruntime.MessageDialogOptions{Type: wruntime.QuestionDialog, Title: "发布任务正在执行", Message: "可以继续等待，或取消任务后退出。已提交的商店结果会保留。", Buttons: []string{"继续等待", "取消任务并退出"}, DefaultButton: "继续等待", CancelButton: "继续等待"}
	if platform == "windows" {
		options.Message = "是否取消正在运行的任务并退出？选择“否”继续等待。已提交的商店结果会保留。"
		options.Buttons = []string{"Yes", "No"}
		options.DefaultButton, options.CancelButton = "No", "No"
	}
	return options
}
func shouldCancelOnClose(platform, result string) bool {
	if platform == "windows" {
		return result == "Yes"
	}
	return result == "取消任务并退出"
}

// Confirm uses a native dialog because WKWebView does not implement window.confirm.
func (a *App) Confirm(message string) (bool, error) {
	options := confirmationOptions(runtime.GOOS, message)
	result, err := wruntime.MessageDialog(a.ctx, options)
	return confirmationAccepted(runtime.GOOS, result), err
}
func confirmationOptions(platform, message string) wruntime.MessageDialogOptions {
	options := wruntime.MessageDialogOptions{Type: wruntime.QuestionDialog, Title: "请确认", Message: message, Buttons: []string{"取消", "继续"}, DefaultButton: "取消", CancelButton: "取消"}
	if platform == "windows" {
		options.Buttons = []string{"Yes", "No"}
		options.DefaultButton, options.CancelButton = "No", "No"
	}
	return options
}
func confirmationAccepted(platform, result string) bool {
	if platform == "windows" {
		return result == "Yes"
	}
	return result == "继续"
}
func (a *App) ready() error {
	if a.startupErr != nil {
		return fmt.Errorf("本地数据库初始化失败: %w", a.startupErr)
	}
	if a.service == nil {
		return fmt.Errorf("软件正在初始化")
	}
	return nil
}
func (a *App) Schemas() ([]desktop.Schema, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	return a.service.Schemas(), nil
}

// OpenCredentialDocs opens only the registered store's public documentation.
// Credentials are never included in the URL.
func (a *App) OpenCredentialDocs(name string) error {
	if err := a.ready(); err != nil {
		return err
	}
	name = strings.SplitN(name, ".", 2)[0]
	for _, schema := range a.service.Schemas() {
		if schema.Name == name && schema.ConsoleURL != "" {
			wruntime.BrowserOpenURL(a.ctx, schema.ConsoleURL)
			return nil
		}
	}
	return fmt.Errorf("该商店暂无获取凭证的文档入口")
}
func (a *App) ListProfiles() ([]desktop.ProfileSummary, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	return a.service.ListProfiles()
}
func (a *App) EditProfile(id string) (desktop.Profile, error) {
	if err := a.ready(); err != nil {
		return desktop.Profile{}, err
	}
	return a.service.EditProfile(id)
}
func (a *App) PublishProfile(id string) (desktop.Profile, error) {
	if err := a.ready(); err != nil {
		return desktop.Profile{}, err
	}
	return a.service.PublishProfile(id)
}
func (a *App) SaveProfile(p desktop.Profile) (string, error) {
	if err := a.ready(); err != nil {
		return "", err
	}
	return a.service.SaveProfile(p)
}
func (a *App) DeleteProfile(id string) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.service.DeleteProfile(id)
}
func (a *App) ExportProfiles(ids []string) (string, error) {
	if err := a.ready(); err != nil {
		return "", err
	}
	path, err := wruntime.SaveFileDialog(a.ctx, wruntime.SaveDialogOptions{Title: "导出配置（含明文凭证，请妥善保管）", DefaultFilename: "shengshu-config.json", Filters: []wruntime.FileFilter{{DisplayName: "JSON 配置文件", Pattern: "*.json"}}})
	if err != nil || path == "" {
		return "", err
	}
	if err = a.service.ExportProfiles(path, ids); err != nil {
		return "", err
	}
	return path, nil
}
func (a *App) ImportProfiles() (int, error) {
	if err := a.ready(); err != nil {
		return 0, err
	}
	path, err := wruntime.OpenFileDialog(a.ctx, wruntime.OpenDialogOptions{Title: "导入 JSON 配置（新增，不覆盖已有配置）", Filters: []wruntime.FileFilter{{DisplayName: "JSON 配置文件", Pattern: "*.json"}}})
	if err != nil || path == "" {
		return 0, err
	}
	return a.service.ImportProfiles(path)
}
func (a *App) ParsePackage(path string) (desktop.PackageInfo, error) {
	if err := a.ready(); err != nil {
		return desktop.PackageInfo{}, err
	}
	return a.service.ParsePackage(path)
}
func (a *App) StartPublish(r desktop.PublishRequest) (string, error) {
	if err := a.ready(); err != nil {
		return "", err
	}
	return a.service.Start(r)
}
func (a *App) Diagnose(id, name string) (string, error) {
	if err := a.ready(); err != nil {
		return "", err
	}
	return a.service.Diagnose(id, name)
}
func (a *App) GetJob(id string) (desktop.Job, error) {
	if err := a.ready(); err != nil {
		return desktop.Job{}, err
	}
	return a.service.GetJob(id)
}
func (a *App) ListJobs() ([]desktop.Job, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	return a.service.ListJobs(), nil
}
func (a *App) QueryHistory(q desktop.HistoryQuery) (desktop.HistoryPage, error) {
	if err := a.ready(); err != nil {
		return desktop.HistoryPage{}, err
	}
	return a.service.QueryHistory(q), nil
}
func (a *App) HistoryDetails(id string) ([]desktop.Job, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	return a.service.HistoryDetails(id)
}
func (a *App) WorkspaceJobs(ids []string) ([]desktop.Job, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	return a.service.WorkspaceJobs(ids), nil
}
func (a *App) RetryHistory(id string, names []string) (string, error) {
	if err := a.ready(); err != nil {
		return "", err
	}
	return a.service.RetryHistory(id, names)
}
func (a *App) CancelPublish(id string) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.service.Cancel(id)
}
func (a *App) RetryStores(id string, names []string) (string, error) {
	if err := a.ready(); err != nil {
		return "", err
	}
	return a.service.Retry(id, names)
}
func (a *App) RefreshAudit(id, name string) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.service.RefreshAudit(id, name)
}
func (a *App) RefreshGooglePlayAudit(id, name, track string, versionCode int32) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.service.RefreshGooglePlayAudit(id, name, track, versionCode)
}
func (a *App) SetAuditWatching(id, name string, watching bool) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.service.SetAuditWatching(id, name, watching)
}
func (a *App) GetSettings() (desktop.Settings, error) {
	if err := a.ready(); err != nil {
		return desktop.Settings{}, err
	}
	return a.service.Settings()
}
func (a *App) SaveSettings(v desktop.Settings) error {
	if err := a.ready(); err != nil {
		return err
	}
	if err := a.service.SaveSettings(v); err != nil {
		return err
	}
	a.closeToTray.Store(v.CloseToTray)
	return nil
}
func (a *App) TestFeishuWebhook(url string) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.service.TestFeishuWebhook(a.ctx, url)
}
func (a *App) DataDirectory() string { return a.dir }
func (a *App) ChoosePackage() (string, error) {
	return wruntime.OpenFileDialog(a.ctx, wruntime.OpenDialogOptions{Title: "选择安装包", Filters: []wruntime.FileFilter{{DisplayName: "安装包", Pattern: "*.apk;*.aab;*.app;*.hap"}}})
}
func (a *App) ImportCredential() (string, error) {
	path, err := wruntime.OpenFileDialog(a.ctx, wruntime.OpenDialogOptions{Title: "导入凭证正文", Filters: []wruntime.FileFilter{{DisplayName: "JSON / PEM / 证书", Pattern: "*.json;*.pem;*.cer;*.txt"}}})
	if err != nil || path == "" {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.Size() > 2<<20 {
		return "", fmt.Errorf("凭证文件不能超过 2 MB")
	}
	b, err := os.ReadFile(path)
	return string(b), err
}
func (a *App) Platform() string { return runtime.GOOS }
func (a *App) DiagnosePackage(id, name, pkg string) (string, error) {
	if err := a.ready(); err != nil {
		return "", err
	}
	return a.service.DiagnosePackage(id, name, pkg)
}
func (a *App) ChooseImages() ([]string, error) {
	return wruntime.OpenMultipleFilesDialog(a.ctx, wruntime.OpenDialogOptions{Title: "选择图片（可多选，顺序可在表单调整）", Filters: []wruntime.FileFilter{{DisplayName: "图片", Pattern: "*.png;*.jpg;*.jpeg;*.webp"}}})
}
func (a *App) ImagePreview(path string) (string, error) {
	return desktop.ImagePreview(path)
}
func (a *App) ImportText() (string, error) {
	path, err := wruntime.OpenFileDialog(a.ctx, wruntime.OpenDialogOptions{Title: "导入更新说明 / 描述", Filters: []wruntime.FileFilter{{DisplayName: "文本", Pattern: "*.txt;*.md"}}})
	if err != nil || path == "" {
		return "", err
	}
	return desktop.ReadTextFile(path)
}
func (a *App) ImportListing() (*listing.File, error) {
	path, err := wruntime.OpenFileDialog(a.ctx, wruntime.OpenDialogOptions{Title: "导入商店资料 JSON", Filters: []wruntime.FileFilter{{DisplayName: "商店资料 JSON", Pattern: "*.json"}}})
	if err != nil || path == "" {
		return nil, err
	}
	ls, err := desktop.ImportListingJSON(path)
	if err != nil {
		return nil, fmt.Errorf("资料文件格式错误或引用文件不可读取")
	}
	return ls, nil
}
