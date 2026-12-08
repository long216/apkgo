package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KevinGong2013/apkgo/v4/pkg/apkgo"
	"github.com/KevinGong2013/apkgo/v4/pkg/store"
)

func init() {
	for _, name := range []string{"desktopcn", "desktopglobal"} {
		store.Register(name, store.ConfigSchema{Name: name, AcceptsAAB: true}, func(map[string]string) (store.Store, error) { return nil, nil })
	}
}

type fakeEngine struct {
	mu     sync.Mutex
	calls  []apkgo.Job
	block  bool
	failCN bool
	secret string
}

func (f *fakeEngine) Run(ctx context.Context, j apkgo.Job) (*apkgo.Result, error) {
	f.mu.Lock()
	f.calls = append(f.calls, j)
	f.mu.Unlock()
	if f.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if f.failCN && j.Stores[0] == "desktopcn" {
		return nil, errors.New("credential rejected " + f.secret)
	}
	results := []*store.UploadResult{}
	for _, name := range j.Stores {
		results = append(results, &store.UploadResult{Store: name, Success: true})
	}
	return &apkgo.Result{Results: results}, nil
}
func (f *fakeEngine) Diagnose(context.Context, apkgo.DiagnoseJob) (*apkgo.DiagnoseResult, error) {
	return &apkgo.DiagnoseResult{}, nil
}
func fixture(t *testing.T) (*Service, Profile, PublishRequest) {
	t.Helper()
	dir := t.TempDir()
	s, err := NewService(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	cn := filepath.Join(dir, "cn.aab")
	global := filepath.Join(dir, "global.aab")
	for path, pkg := range map[string]string{cn: "com.cn", global: "com.global"} {
		writeAABFixture(t, path, aabTestManifest(pkg, true))
	}
	packages := map[string]PackageInput{"domestic": {Path: cn, PackageName: "com.cn"}, "overseas": {Path: global, PackageName: "com.global"}}
	p := Profile{Name: "测试应用", Channels: []Channel{{Store: "desktopcn", Credentials: map[string]string{"token": "cn-secret"}}, {Store: "desktopglobal", Credentials: map[string]string{"token": "global-secret"}}}}
	p.ID, err = s.SaveProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	return s, p, PublishRequest{ProfileID: p.ID, Packages: packages, Bindings: map[string]string{"desktopcn": "domestic", "desktopglobal": "overseas"}, Stores: []string{"desktopcn", "desktopglobal"}, Notes: "更新", DryRun: true}
}
func waitJob(t *testing.T, s *Service, id string) Job {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		j, err := s.GetJob(id)
		if err != nil {
			t.Fatal(err)
		}
		if j.State != "running" {
			s.Wait()
			return j
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("job timed out")
	return Job{}
}

func TestReleaseNotesFollowPackageRegion(t *testing.T) {
	s, _, req := fixture(t)
	engine := &fakeEngine{}
	s.engine = engine
	overseas := "User experience improves and bug fixes."
	req.Notes = "优化部分细节,提升用户体验。"
	req.OverseasNotes = &overseas
	preflight, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	pre := waitJob(t, s, preflight)
	if pre.State != "succeeded" || pre.Request.OverseasNotes == nil || *pre.Request.OverseasNotes != overseas {
		t.Fatal("preflight did not save the overseas notes", pre)
	}
	req.DryRun, req.PreflightID = false, preflight
	id, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	if job := waitJob(t, s, id); job.State != "succeeded" {
		t.Fatal(job)
	}
	if len(engine.calls) != 4 {
		t.Fatalf("expected two checks and two submissions, got %d", len(engine.calls))
	}
	wantByStore := map[string]string{"desktopcn": "优化部分细节,提升用户体验。", "desktopglobal": overseas}
	for _, call := range engine.calls {
		want := wantByStore[call.Stores[0]]
		if call.Notes != want {
			t.Errorf("%s notes = %q, want %q", call.Stores[0], call.Notes, want)
		}
	}
}

func TestTaskBindingsAreRequiredAndIndependent(t *testing.T) {
	s, p, req := fixture(t)
	engine := &fakeEngine{}
	s.engine = engine
	missing := req
	missing.Bindings = nil
	if _, err := s.Start(missing); err == nil {
		t.Fatal("publish accepted without task bindings")
	}
	req.Bindings = map[string]string{"desktopcn": "overseas", "desktopglobal": "domestic"}
	id, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, s, id); j.State != "succeeded" {
		t.Fatal(j)
	}
	engine.mu.Lock()
	defer engine.mu.Unlock()
	if engine.calls[0].Config.Stores["desktopglobal"]["package_name"] != "com.cn" || engine.calls[1].Config.Stores["desktopcn"]["package_name"] != "com.global" {
		t.Fatal("task binding did not override store region")
	}
	edited, _ := s.EditProfile(p.ID)
	b, _ := json.Marshal(edited)
	if strings.Contains(string(b), "packages") || strings.Contains(string(b), "region") {
		t.Fatal("profile contains publish parameters")
	}
}

func TestLegacyProfileMigrationPreservesAccountsAndHistory(t *testing.T) {
	s, _, _ := fixture(t)
	legacy := `{"id":"legacy","name":"旧配置","packages":{"domestic":{"path":"old.apk"}},"channels":[{"store":"desktopcn","region":"domestic","credentials":{"token":"keep","package_name":"com.old"}}]}`
	history := `{"id":"oldjob","request":{"packages":{"domestic":{"path":"old.apk"}}},"attempts":[{"store":"desktopcn","region":"domestic","state":"failed"}]}`
	if _, err := s.db.db.Exec("INSERT INTO profiles VALUES(?,?,?)", "legacy", "旧配置", legacy); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.db.Exec("INSERT INTO jobs VALUES(?,?,?,?)", "oldjob", now(), history, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.db.Exec("PRAGMA user_version=1"); err != nil {
		t.Fatal(err)
	}
	if err := s.db.migrate(); err != nil {
		t.Fatal(err)
	}
	var body string
	if err := s.db.db.QueryRow("SELECT body FROM profiles WHERE id='legacy'").Scan(&body); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body, "packages") || strings.Contains(body, "region") || strings.Contains(body, "package_name") || !strings.Contains(body, "keep") {
		t.Fatal("profile migration lost credentials or retained publish fields", body)
	}
	if err := s.db.db.QueryRow("SELECT body FROM jobs WHERE id='oldjob'").Scan(&body); err != nil {
		t.Fatal(err)
	}
	var j Job
	if err := json.Unmarshal([]byte(body), &j); err != nil {
		t.Fatal(err)
	}
	if j.Request.Bindings["desktopcn"] != "domestic" || j.Request.Packages["domestic"].Path != "old.apk" {
		t.Fatal("history routing lost", j)
	}
}

func TestRetryUsesHistoricalPackagesWithCurrentCredentials(t *testing.T) {
	s, p, req := fixture(t)
	engine := &fakeEngine{}
	s.engine = engine
	preID, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, s, preID); j.State != "succeeded" {
		t.Fatal(j)
	}
	req.DryRun, req.PreflightID = false, preID
	engine.failCN = true
	id, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, s, id); j.State != "partial_failed" {
		t.Fatal(j)
	}
	p.Channels[0].Credentials["token"] = "replacement-secret"
	if _, err = s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	engine.failCN = false
	retryID, err := s.Retry(id, []string{"desktopcn"})
	if err != nil {
		t.Fatal(err)
	}
	retry := waitJob(t, s, retryID)
	if retry.State != "succeeded" || retry.Request.Bindings["desktopcn"] != "domestic" || retry.Request.Packages["domestic"] != req.Packages["domestic"] {
		t.Fatal("retry lost original publish parameters", retry)
	}
	engine.mu.Lock()
	defer engine.mu.Unlock()
	last := engine.calls[len(engine.calls)-1]
	if last.Config.Stores["desktopcn"]["token"] != "replacement-secret" || len(last.Stores) != 1 {
		t.Fatal("retry did not use current credentials for failed store")
	}
}
func TestSeparatePackagesAndPreflight(t *testing.T) {
	s, _, req := fixture(t)
	req.Notes = ""
	engine := &fakeEngine{}
	s.engine = engine
	id, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	pre := waitJob(t, s, id)
	if pre.State != "succeeded" {
		t.Fatal(pre)
	}
	engine.mu.Lock()
	if len(engine.calls) != 2 {
		t.Fatal(engine.calls)
	}
	if engine.calls[0].Config.Stores["desktopcn"]["package_name"] != "com.cn" || engine.calls[1].Config.Stores["desktopglobal"]["package_name"] != "com.global" {
		t.Fatal("package routing mixed")
	}
	if engine.calls[0].Config.Stores["desktopcn"]["token"] != "cn-secret" {
		t.Fatal("credential mixed")
	}
	engine.mu.Unlock()
	req.DryRun = false
	req.PreflightID = id
	live, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	if waitJob(t, s, live).State != "succeeded" {
		t.Fatal("publish failed")
	}
}
func TestOPPORequiresReleaseNotes(t *testing.T) {
	s, profile, req := fixture(t)
	profile.Channels = append(profile.Channels, Channel{Store: "oppo.team"})
	if _, err := s.SaveProfile(profile); err != nil {
		t.Fatal(err)
	}
	req.Stores = []string{"oppo.team"}
	req.Bindings = map[string]string{"oppo.team": "domestic"}
	req.Notes = " "
	if _, err := s.Start(req); err == nil || !strings.Contains(err.Error(), "OPPO 更新说明") {
		t.Fatalf("unexpected validation result: %v", err)
	}
}

func TestChangedPackageInvalidatesConfirmation(t *testing.T) {
	s, _, req := fixture(t)
	s.engine = &fakeEngine{}
	id, _ := s.Start(req)
	waitJob(t, s, id)
	_ = os.WriteFile(req.Packages["domestic"].Path, []byte("changed"), 0600)
	req.DryRun = false
	req.PreflightID = id
	live, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, s, live)
	if j.State != "failed" || !strings.Contains(j.Error, "已改变") {
		t.Fatal(j)
	}
}
func TestDiagnosticHistoryHasEmptyPackages(t *testing.T) {
	s, p, _ := fixture(t)
	s.engine = &fakeEngine{}
	id, err := s.Diagnose(p.ID, "desktopcn")
	if err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, s, id)
	if j.Request.Packages == nil || len(j.Request.Packages) != 0 || len(j.Attempts) != 1 {
		t.Fatal("diagnostic should contain an empty package map and its store", j)
	}
	jobs, err := s.db.jobs()
	if err != nil || len(jobs) != 1 || jobs[0].Request.Packages == nil {
		t.Fatal("empty package map lost in persisted history", jobs, err)
	}
}

func TestPreflightCannotBeSubmittedTwice(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "partial_failure"}[fail], func(t *testing.T) {
			s, _, req := fixture(t)
			engine := &fakeEngine{}
			s.engine = engine
			preID, err := s.Start(req)
			if err != nil {
				t.Fatal(err)
			}
			waitJob(t, s, preID)
			req.DryRun, req.PreflightID = false, preID
			engine.failCN = fail
			liveID, err := s.Start(req)
			if err != nil {
				t.Fatal(err)
			}
			waitJob(t, s, liveID)
			if _, err := s.Start(req); err == nil || !strings.Contains(err.Error(), "已用于正式提交") {
				t.Fatal("duplicate confirmation accepted", err)
			}
			// Load persisted history exactly as a new process does.
			reloaded, err := NewService(s.dir, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer reloaded.Close()
			if _, err := reloaded.Start(req); err == nil || !strings.Contains(err.Error(), "已用于正式提交") {
				t.Fatal("duplicate confirmation accepted after history reload", err)
			}
			engine.mu.Lock()
			calls := len(engine.calls)
			engine.mu.Unlock()
			if calls != 4 {
				t.Fatal("duplicate upload reached engine", calls)
			}
		})
	}
}

func TestPreflightAccountsSubmitIndependentlyAndSurviveRestart(t *testing.T) {
	s, _, req := fixture(t)
	engine := &fakeEngine{}
	s.engine = engine
	preID, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	if waitJob(t, s, preID).State != "succeeded" {
		t.Fatal("preflight failed")
	}
	if page := s.QueryHistory(HistoryQuery{}); page.Total != 0 {
		t.Fatal("preflight appeared before confirmation", page)
	}
	if rows, err := s.db.jobs(); err != nil || len(rows) != 0 {
		t.Fatal("preflight was persisted before confirmation", rows, err)
	}
	if jobs := s.WorkspaceJobs([]string{preID}); len(jobs) != 1 || jobs[0].ID != preID {
		t.Fatal("release form cannot retrieve its preflight", jobs)
	}
	req.DryRun, req.PreflightID = false, preID
	names := append([]string(nil), req.Stores...)
	req.Stores = names[:1]
	live, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, s, live)
	if j.State != "succeeded" || len(j.Attempts) != 1 || j.Attempts[0].Store != names[0] {
		t.Fatal("wrong account submitted", j)
	}
	if _, err := s.Start(req); err == nil {
		t.Fatal("duplicate account accepted")
	}
	page := s.QueryHistory(HistoryQuery{Quick: "confirm"})
	if page.Total != 1 || len(page.Items[0].Accounts) != 2 {
		t.Fatal("pending account disappeared", page)
	}
	if page.Items[0].Kind != "publish" || page.Items[0].CreatedAt != j.CreatedAt {
		t.Fatal("history must start at the first formal submission", page)
	}
	for _, row := range page.Items[0].Accounts {
		if row.Attempt.Store == names[0] && (row.PreflightID != "" || row.PreflightOnly) {
			t.Fatal("submitted account still pending", row)
		}
		if row.Attempt.Store == names[1] && (row.PreflightID != preID || !row.PreflightOnly) {
			t.Fatal("remaining preflight lost", row)
		}
	}
	reloaded, err := NewService(s.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Close()
	reloaded.engine = engine
	req.Stores = names[1:]
	live, err = reloaded.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, reloaded, live); j.State != "succeeded" || len(j.Attempts) != 1 || j.Attempts[0].Store != names[1] {
		t.Fatal("remaining account failed", j)
	}
	if reloaded.QueryHistory(HistoryQuery{Quick: "confirm"}).Total != 0 {
		t.Fatal("completed accounts still confirmable")
	}
	_ = reloaded.mutate(live, func(j *Job) { j.State = "failed"; j.Attempts[0].State = "failed" })
	retryID, err := reloaded.RetryHistory(preID, names[1:])
	if err != nil {
		t.Fatal("separately submitted account cannot retry", err)
	}
	retry := waitJob(t, reloaded, retryID)
	retry.Request.DryRun, retry.Request.PreflightID = false, retryID
	live, err = reloaded.Start(retry.Request)
	if err != nil {
		t.Fatal(err)
	}
	if waitJob(t, reloaded, live).State != "succeeded" {
		t.Fatal("account retry failed")
	}
	engine.mu.Lock()
	defer engine.mu.Unlock()
	if len(engine.calls) != 6 {
		t.Fatal("unexpected uploads", len(engine.calls))
	}
}

func TestAccountConfirmationStillValidatesOriginalParameters(t *testing.T) {
	s, _, req := fixture(t)
	engine := &fakeEngine{}
	s.engine = engine
	preID, _ := s.Start(req)
	waitJob(t, s, preID)
	req.DryRun, req.PreflightID = false, preID
	req.Stores = req.Stores[:1]
	req.Notes = "changed notes"
	live, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, s, live); j.State != "failed" || !strings.Contains(j.Error, "已改变") {
		t.Fatal("changed parameters accepted", j)
	}
	engine.mu.Lock()
	defer engine.mu.Unlock()
	if len(engine.calls) != 2 {
		t.Fatal("changed parameters reached upload")
	}
}

func TestUnreadablePackageOnlyFailsItsPreflightGroup(t *testing.T) {
	for _, region := range []string{"domestic", "overseas"} {
		t.Run(region, func(t *testing.T) {
			s, _, req := fixture(t)
			engine := &fakeEngine{}
			s.engine = engine
			// Both paths are validated fixture files; remove only this test's package.
			if err := os.Remove(req.Packages[region].Path); err != nil {
				t.Fatal(err)
			}
			id, err := s.Start(req)
			if err != nil {
				t.Fatal(err)
			}
			j := waitJob(t, s, id)
			if j.State != "partial_failed" || j.Fingerprint != "" {
				t.Fatal("partial preflight should not have a usable fingerprint", j)
			}
			for _, attempt := range j.Attempts {
				if attempt.Region == region {
					if attempt.State != "failed" || attempt.Error == "" {
						t.Fatal("missing file group not marked failed", attempt)
					}
				} else if attempt.State != "succeeded" {
					t.Fatal("valid package group did not continue", attempt)
				}
			}
			engine.mu.Lock()
			calls := len(engine.calls)
			engine.mu.Unlock()
			if calls != 1 {
				t.Fatal("wrong number of valid package groups executed", calls)
			}
			req.DryRun, req.PreflightID = false, id
			if _, err := s.Start(req); err == nil {
				t.Fatal("partial preflight accepted for formal submission")
			}
		})
	}
}
func TestPartialFailureContinuesAndRedacts(t *testing.T) {
	s, p, req := fixture(t)
	s.engine = &fakeEngine{failCN: true, secret: "cn-secret"}
	id, _ := s.Start(req)
	j := waitJob(t, s, id)
	if j.State != "partial_failed" || j.Attempts[1].State != "succeeded" {
		t.Fatal(j)
	}
	b, _ := json.Marshal(j)
	if strings.Contains(string(b), "cn-secret") || strings.Contains(string(b), "global-secret") {
		t.Fatal("secret in history")
	}
	edited, err := s.EditProfile(p.ID)
	if err != nil || edited.Channels[0].Credentials["token"] != "cn-secret" {
		t.Fatal("credential not filled")
	}
	p.Channels[0].Credentials["token"] = "updated"
	if _, err = s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	edited, _ = s.EditProfile(p.ID)
	if edited.Channels[0].Credentials["token"] != "updated" {
		t.Fatal("credential update failed")
	}
}
func TestCancelAndSingleTask(t *testing.T) {
	s, _, req := fixture(t)
	s.engine = &fakeEngine{block: true}
	id, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Start(req); err == nil {
		t.Fatal("allowed concurrent tasks")
	}
	if err = s.Cancel(id); err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, s, id)
	if j.State != "cancelled" || j.Attempts[1].State != "cancelled" {
		t.Fatal(j)
	}
	if rows, err := s.db.jobs(); err != nil || len(rows) != 0 {
		t.Fatal("cancelled preflight left a database record", rows, err)
	}
	if _, err = s.Start(req); err != nil {
		t.Fatal(err)
	}
	if _, err = s.GetJob(id); err == nil {
		t.Fatal("a new preflight did not replace the old result")
	}
}
func TestCredentialFilesAreLocalAndCleaned(t *testing.T) {
	s, _, _ := fixture(t)
	cfg, cleanup, err := s.materialize("test", "overseas", PackageInput{PackageName: "com.global"}, []Channel{{Store: "googleplay", Credentials: map[string]string{"json_key_file": "{\"private_key\":\"secret\"}"}}})
	if err != nil {
		t.Fatal(err)
	}
	path := cfg.Stores["googleplay"]["json_key_file"]
	b, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(b), "private_key") {
		t.Fatal("credential file absent")
	}
	cleanup()
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("credential file remains")
	}
}
func TestRecoverInterruptedKeepsSuccess(t *testing.T) {
	dir := t.TempDir()
	s, err := NewService(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	j := Job{ID: "old", CreatedAt: now(), State: "running", Attempts: []Attempt{{Store: "huawei", State: "succeeded"}, {Store: "honor", State: "running"}}}
	if err = s.db.saveJob(j); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	s, err = NewService(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	loaded, _ := s.GetJob("old")
	if loaded.State != "interrupted" || loaded.Attempts[0].State != "succeeded" || loaded.Attempts[1].State != "interrupted" {
		t.Fatal(loaded)
	}
}
func TestRegistryAndCapabilities(t *testing.T) {
	s, _, req := fixture(t)
	if len(s.Schemas()) < 13 {
		t.Fatal("missing stores")
	}
	pkg := req.Packages["domestic"]
	if err := s.validatePackage(pkg, []Channel{{Store: "huawei"}}); err == nil {
		t.Fatal("huawei accepted aab")
	}
	if err := s.validatePackage(pkg, []Channel{{Store: "googleplay"}}); err != nil {
		t.Fatal(err)
	}
}

func TestRetryUsesCurrentCredentialsAndKeepsOriginal(t *testing.T) {
	s, p, req := fixture(t)
	f := &fakeEngine{}
	s.engine = f
	preID, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, s, preID)
	f.failCN = true
	f.secret = "cn-secret"
	req.DryRun = false
	req.PreflightID = preID
	originalID, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	original := waitJob(t, s, originalID)
	if original.State != "partial_failed" {
		t.Fatal(original)
	}
	p.Channels[0].Credentials["token"] = "new-secret"
	if _, err = s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	f.failCN = false
	retryID, err := s.Retry(originalID, []string{"desktopcn"})
	if err != nil {
		t.Fatal(err)
	}
	retry := waitJob(t, s, retryID)
	if len(retry.Attempts) != 1 || retry.ParentID != originalID || retry.State != "succeeded" {
		t.Fatal(retry)
	}
	f.mu.Lock()
	last := f.calls[len(f.calls)-1]
	f.mu.Unlock()
	if last.Config.Stores["desktopcn"]["token"] != "new-secret" {
		t.Fatal("stale credential")
	}
	confirmed := retry.Request
	confirmed.DryRun = false
	confirmed.PreflightID = retryID
	finalID, err := s.Start(confirmed)
	if err != nil {
		t.Fatal(err)
	}
	final := waitJob(t, s, finalID)
	if final.ParentID != originalID {
		t.Fatal("lost retry parent")
	}
	unchanged, _ := s.GetJob(originalID)
	if unchanged.State != original.State {
		t.Fatal("original overwritten")
	}
	public, err := s.PublishProfile(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if public.Channels[0].Credentials != nil {
		t.Fatal("credential on publish page")
	}
}
