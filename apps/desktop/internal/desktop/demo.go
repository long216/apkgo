package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/KevinGong2013/apkgo/v4/pkg/apk"
	"github.com/KevinGong2013/apkgo/v4/pkg/apkgo"
	"github.com/KevinGong2013/apkgo/v4/pkg/store"
	"github.com/KevinGong2013/apkgo/v4/pkg/uploader"
)

// NewDemoService uses a separate database and an engine that never calls store APIs.
// The supplied repository provides only existing test APKs, not runtime core code.
func NewDemoService(dir, repository string, emit func(string, any)) (*Service, error) {
	s, err := NewService(dir, emit)
	if err != nil {
		return nil, err
	}
	s.engine = demoEngine{delay: 200 * time.Millisecond, auditCounts: &sync.Map{}}
	if err := s.seedDemo(repository); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Service) seedDemo(repository string) error {
	packageDir := filepath.Join(s.dir, "演示安装包")
	if err := os.MkdirAll(packageDir, 0700); err != nil {
		return err
	}
	packages := map[string]PackageInput{}
	for region, source := range map[string]string{
		"domestic": "pkg/store/xiaomi/testdata/helloworld.apk",
		"overseas": "pkg/apk/testdata/multilocale.apk",
	} {
		data, err := os.ReadFile(filepath.Join(repository, source))
		if err != nil {
			return fmt.Errorf("读取仓库测试 APK 失败: %w", err)
		}
		path := filepath.Join(packageDir, region+"-demo.apk")
		// Preserve user edits to demo files as well as existing accounts and history.
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err == nil {
			_, writeErr := f.Write(data)
			closeErr := f.Close()
			if writeErr != nil {
				return writeErr
			}
			if closeErr != nil {
				return closeErr
			}
		} else if !os.IsExist(err) {
			return err
		}
		info, err := apk.Parse(path)
		if err != nil {
			return err
		}
		packages[region] = PackageInput{Path: path, PackageName: info.PackageName}
	}
	channels := []Channel{
		{Store: "huawei", Account: "演示国内账号", Credentials: map[string]string{"client_id": "DEMO_CLIENT_ID", "client_secret": "DEMO_SECRET_NOT_REAL", "app_id": "DEMO_APP_ID"}},
		{Store: "xiaomi", Account: "演示小米账号", Credentials: map[string]string{"email": "demo@example.invalid", "private_key": "DEMO_OK"}},
		{Store: "googleplay", Account: "演示海外账号", Credentials: map[string]string{"track": "internal", "json_key_file": `{"type":"service_account","project_id":"demo-not-real","client_email":"demo@example.invalid","private_key":"DEMO_PRIVATE_KEY_NOT_REAL"}`}},
	}
	profiles := []Profile{
		{ID: "demo-profile-success", Name: "【演示】多商店成功", Channels: channels},
		{ID: "demo-profile-mixed", Name: "【演示】部分失败与重试", Channels: []Channel{channels[0], {Store: "xiaomi", Account: "把私钥改成 DEMO_OK 后重试成功", Credentials: map[string]string{"email": "demo@example.invalid", "private_key": "DEMO_FAIL"}}, channels[2]}},
		{ID: "demo-profile-empty", Name: "【演示】未配置凭证", Channels: []Channel{{Store: "huawei", Account: "测试凭证填写与诊断", Credentials: map[string]string{}}}},
	}
	tx, err := s.db.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, p := range profiles {
		body, err := json.Marshal(p)
		if err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO profiles VALUES(?,?,?) ON CONFLICT(id) DO NOTHING", p.ID, p.Name, string(body)); err != nil {
			return err
		}
	}
	states := []string{"succeeded", "partial_failed", "failed", "cancelled", "interrupted"}
	for i, state := range states {
		p := profiles[0]
		if state == "partial_failed" || state == "failed" {
			p = profiles[1]
		}
		created := time.Now().Add(-time.Duration(i+1) * time.Hour)
		j := Job{ID: "demo-job-" + state, ProfileName: p.Name, Kind: "publish", State: state, CreatedAt: created.UTC().Format(time.RFC3339Nano), FinishedAt: created.Add(time.Minute).UTC().Format(time.RFC3339Nano), Request: PublishRequest{ProfileID: p.ID, Packages: packages, Bindings: map[string]string{"huawei": "domestic", "xiaomi": "domestic", "googleplay": "overseas"}, Stores: []string{"huawei", "xiaomi", "googleplay"}, Notes: "【模拟记录】修复已知问题，优化发布体验。未进行真实上传。", TimeoutSeconds: 600}, Attempts: []Attempt{}}
		for _, c := range p.Channels {
			attemptState := state
			if state == "partial_failed" {
				attemptState = "succeeded"
				if c.Store == "xiaomi" {
					attemptState = "failed"
				}
			}
			a := Attempt{Store: c.Store, Region: j.Request.Bindings[c.Store], Account: c.Account, State: attemptState, Phase: "publishing", Bytes: 100 << 20, Total: 100 << 20, DurationMs: 12345}
			if c.Store == "googleplay" {
				a.Track = c.Credentials["track"]
			}
			if attemptState == "succeeded" {
				a.ExternalID = "DEMO-SUBMISSION-" + c.Store
			} else {
				a.Bytes = 40 << 20
				a.Error = "【模拟】" + map[string]string{"failed": "商店拒绝凭证；可修改账号后重试", "cancelled": "用户取消发布", "interrupted": "应用退出，任务中断"}[attemptState]
			}
			j.Attempts = append(j.Attempts, a)
		}
		body, _ := json.Marshal(j)
		if _, err := tx.Exec("INSERT INTO jobs VALUES(?,?,?,?) ON CONFLICT(id) DO NOTHING", j.ID, j.CreatedAt, string(body), ""); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	jobs, err := s.db.jobs()
	if err != nil {
		return err
	}
	for i := range jobs {
		j := jobs[i]
		changed := false
		if strings.HasPrefix(j.ID, "demo-job-") {
			for k := range j.Attempts {
				a := &j.Attempts[k]
				if a.VersionCode == 0 {
					pkg := j.Request.Packages[a.Region]
					if parsed, err := s.ParsePackage(pkg.Path); err == nil && parsed.Info.PackageName == pkg.PackageName {
						a.VersionCode, a.VersionName = parsed.Info.VersionCode, parsed.Info.VersionName
						changed = true
					}
				}
				if a.State == "succeeded" && a.Review == nil {
					a.Review = &ReviewStatus{State: "pending", Watching: true, NextCheckAt: now()}
					changed = true
				}
			}
		}
		if changed {
			if err := s.db.saveJob(j); err != nil {
				return err
			}
		}
		s.jobs[j.ID] = &j
	}
	return nil
}

type demoEngine struct {
	delay       time.Duration
	auditCounts *sync.Map
}

func demoWait(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func demoFails(values map[string]string) bool {
	for _, value := range values {
		if value == "DEMO_FAIL" {
			return true
		}
	}
	return false
}

func (e demoEngine) Run(ctx context.Context, j apkgo.Job) (*apkgo.Result, error) {
	results := make([]*store.UploadResult, len(j.Stores))
	var wg sync.WaitGroup
	for i, name := range j.Stores {
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			started := time.Now()
			r := &store.UploadResult{Store: name, DryRun: j.DryRun}
			results[i] = r
			steps := 24
			if j.DryRun {
				steps = 4
			}
			if j.Progress != nil {
				p := j.Progress.ReporterFor(name)
				p.Phase("auth")
				if !j.DryRun {
					p.Phase("uploading")
					p.Total(96 << 20)
				}
			}
			for step := 0; step < steps; step++ {
				if err := demoWait(ctx, e.delay); err != nil {
					// Leave cancellation to Service.finish; do not report a failed upload.
					results[i] = nil
					return
				}
				if !j.DryRun && j.Progress != nil {
					j.Progress.ReporterFor(name).Add(4 << 20)
				}
			}
			r.Success = j.DryRun || !demoFails(j.Config.Stores[name])
			if !r.Success {
				r.Error = "【模拟】凭证被拒绝；把 DEMO_FAIL 改为 DEMO_OK，再重试"
			} else if !j.DryRun {
				r.ExternalID = fmt.Sprintf("DEMO-%s-%d", strings.ToUpper(name), started.UnixNano())
			}
			r.DurationMs = time.Since(started).Milliseconds()
			if j.Progress != nil {
				j.Progress.ReporterFor(name).Phase("publishing")
				j.Progress.MarkDone(name, r.Success, r.Error, time.Since(started))
			}
			if j.Events != nil {
				j.Events(uploader.Event{Type: uploader.EventStoreEnd, Store: name, Result: r})
			}
		}(i, name)
	}
	wg.Wait()
	// Completed results are retained even when another store was cancelled.
	return &apkgo.Result{Results: results}, nil
}

func (e demoEngine) QueryAudit(ctx context.Context, name string, cfg map[string]string, q store.AuditQuery) (store.AuditResult, bool) {
	r := store.AuditResult{Store: name, VersionName: q.VersionName, VersionCode: q.VersionCode}
	if name == "pgyer" || name == "fir" || name == "script" {
		return r, false
	}
	if err := demoWait(ctx, e.delay); err != nil {
		r.Error = err.Error()
		return r, true
	}
	count := int64(3)
	if e.auditCounts != nil {
		key := name + "/" + q.Package + "/" + q.ExternalID
		if name == "googleplay" {
			key = fmt.Sprintf("%s/%s/%d", key, cfg["track"], q.VersionCode)
		}
		counter, _ := e.auditCounts.LoadOrStore(key, &atomic.Int64{})
		count = counter.(*atomic.Int64).Add(1)
	}
	r.State, r.Detail = store.AuditReviewing, "【模拟】商店正在审核本次提交"
	if count >= 3 {
		r.State, r.Detail = store.AuditApproved, "【模拟】审核通过"
		if name == "xiaomi" {
			r.State, r.Detail = store.AuditRejected, "【模拟】审核驳回：隐私政策说明不完整，请补充后重新提交"
		}
	}
	return r, true
}

func (e demoEngine) Diagnose(ctx context.Context, j apkgo.DiagnoseJob) (*apkgo.DiagnoseResult, error) {
	if err := demoWait(ctx, e.delay*4); err != nil {
		return nil, err
	}
	result := &apkgo.DiagnoseResult{}
	for _, name := range j.Stores {
		probe := store.Probe{Name: "模拟凭证诊断", Status: "ok", Detail: "【模拟】凭证检查通过，未访问网络"}
		if demoFails(j.Config.Stores[name]) {
			probe.Status, probe.Detail = "fail", "【模拟】凭证无效，把 DEMO_FAIL 改成 DEMO_OK 后重试"
		}
		result.Stores = append(result.Stores, apkgo.StoreReport{Store: name, Supported: true, Probes: []store.Probe{probe}})
	}
	return result, nil
}
func (e demoEngine) FetchListing(ctx context.Context, job apkgo.ListingJob) (*apkgo.ListingReport, error) {
	if err := demoWait(ctx, e.delay*4); err != nil {
		return nil, err
	}
	result := &apkgo.ListingReport{Package: job.Package}
	for _, name := range job.Stores {
		supported := baseStore(name) == "huawei" || baseStore(name) == "honor" || baseStore(name) == "oppo" || baseStore(name) == "vivo" || baseStore(name) == "tencent"
		row := apkgo.ListingStoreResult{Supported: supported}
		row.Store = name
		if supported {
			row.Brief = "【模拟】应用介绍"
			row.Description = "【模拟】这是本地演示资料，未访问商店，可修改后验证发布表单。"
			row.Notes = []string{"演示模式不下载图片，真实模式按商店能力读取并保存图片。"}
		}
		result.Stores = append(result.Stores, row)
	}
	return result, nil
}
