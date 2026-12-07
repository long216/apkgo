package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KevinGong2013/apkgo/v4/pkg/apkgo"
	"github.com/KevinGong2013/apkgo/v4/pkg/config"
	"github.com/KevinGong2013/apkgo/v4/pkg/listing"
	"github.com/KevinGong2013/apkgo/v4/pkg/store"
)

func TestDesktopRejectsURLPackagesWithoutAnyFetch(t *testing.T) {
	s, _, req := fixture(t)
	engine := &fakeEngine{}
	s.engine = engine
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
	}))
	defer server.Close()
	req.Packages["domestic"] = PackageInput{Path: server.URL + "/app.aab", PackageName: "com.cn"}
	if _, err := s.ParsePackage(req.Packages["domestic"].Path); err == nil {
		t.Fatal("URL parsed by desktop")
	}
	id, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	pre := waitJob(t, s, id)
	if pre.State != "partial_failed" {
		t.Fatal("URL package not rejected", pre)
	}
	if _, err := (coreEngine{}).Run(context.Background(), apkgo.Job{APKFile: req.Packages["domestic"].Path}); err == nil {
		t.Fatal("URL reached core runner")
	}
	if requests.Load() != 0 {
		t.Fatal("desktop downloaded a URL")
	}
}

func TestMultipleAccountsUseCoreWithoutResultOrProgressCollisions(t *testing.T) {
	path, err := filepath.Abs("../../../../pkg/store/xiaomi/testdata/helloworld.apk")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Stores: map[string]map[string]string{"script.first": {"command": "exit 0"}, "script.second": {"command": "exit 0"}}}
	result, err := (coreEngine{}).Run(context.Background(), apkgo.Job{Config: cfg, APKFile: path, Stores: []string{"script.first", "script.second"}, Notes: "test", Listing: &listing.File{Fields: listing.Fields{Description: "shared"}, Stores: map[string]listing.Fields{"script.second": {Description: "override"}}}})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, r := range result.Results {
		if !r.Success || r.Store == "script" || len(r.Listing) != 1 {
			t.Fatal("lost account/listing result", r)
		}
		seen[r.Store] = true
	}
	if !seen["script.first"] || !seen["script.second"] {
		t.Fatal(seen)
	}
	s, _, _ := fixture(t)
	p := Profile{Name: "多账号", Channels: []Channel{{Store: "huawei.a"}, {Store: "huawei.b"}}}
	if _, err := s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	p.Channels[1].Store = "huawei.a"
	if _, err := s.SaveProfile(p); err == nil {
		t.Fatal("duplicate account accepted")
	}
	p.Channels[1].Store = "huawei.../bad"
	if _, err := s.SaveProfile(p); err == nil {
		t.Fatal("unsafe key accepted")
	}
	for _, sc := range s.Schemas() {
		if strings.HasPrefix(sc.Name, adapterPrefix) {
			t.Fatal("internal adapter exposed")
		}
	}
}

func TestOptionsArePassedAndInvalidateConfirmation(t *testing.T) {
	s, p, req := fixture(t)
	engine := &fakeEngine{}
	s.engine = engine
	p.Channels[0].Credentials["before"] = "exit 0"
	p.Channels[0].Credentials["after"] = "exit 0"
	p.Channels[0].Credentials["timeout"] = "3m"
	if _, err := s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	req.ReleaseTime = time.Now().Add(time.Hour).Format(time.RFC3339)
	req.Listing = &listing.File{Fields: listing.Fields{Description: "通用"}, Stores: map[string]listing.Fields{"desktopcn": {Brief: "国内"}}}
	id, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	pre := waitJob(t, s, id)
	if pre.State != "succeeded" {
		t.Fatal(pre)
	}
	call := engine.calls[0]
	if call.ReleaseTime.IsZero() || call.Listing != nil || pre.Request.Listing != nil || call.Config.Stores["desktopcn"]["before"] != "exit 0" || call.Config.Stores["desktopcn"]["timeout"] != "3m" {
		t.Fatal("options not passed", call)
	}
	p.Channels[0].Credentials["before"] = "exit 1"
	if _, err := s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	live := pre.Request
	live.DryRun = false
	live.PreflightID = id
	changed, err := s.Start(live)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, s, changed); j.State != "failed" || !strings.Contains(j.Error, "改变") {
		t.Fatal("changed account hook not invalidated", j)
	}
	req.ReleaseTime = time.Now().Add(-time.Hour).Format(time.RFC3339)
	if _, err := s.Start(req); err == nil {
		t.Fatal("past schedule accepted")
	}
}

func TestLegacyGlobalHooksAreIgnored(t *testing.T) {
	s, p, req := fixture(t)
	s.engine = &fakeEngine{}
	file := filepath.Join(t.TempDir(), "hooks.txt")
	p.Hooks.Before = "exit 1"
	p.Hooks.After = "exit 1"
	if _, err := s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	loaded, _ := s.EditProfile(p.ID)
	if loaded.Hooks.Before != "" || loaded.Hooks.After != "" {
		t.Fatal("removed hooks were retained")
	}
	// Bypass saving to model an existing database from before this removal.
	body, _ := json.Marshal(p)
	if _, err := s.db.db.Exec("UPDATE profiles SET body=? WHERE id=?", string(body), p.ID); err != nil {
		t.Fatal(err)
	}
	id, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	pre := waitJob(t, s, id)
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("preflight executed hooks")
	}
	live := pre.Request
	live.DryRun = false
	live.PreflightID = id
	id, err = s.Start(live)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, s, id); j.State != "succeeded" {
		t.Fatal(j)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("legacy global hooks were executed")
	}
}
func TestPerAccountHookFailuresAreVisibleWithoutLeakingScriptOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix shell fixture")
	}
	s, p, req := fixture(t)
	path, err := filepath.Abs("../../../../pkg/store/xiaomi/testdata/helloworld.apk")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := s.ParsePackage(path)
	if err != nil {
		t.Fatal(err)
	}
	p.Channels = []Channel{{Store: "script.before", Credentials: map[string]string{"command": "exit 0", "before": "echo inline-script-secret >&2; exit 1"}}, {Store: "script.after", Credentials: map[string]string{"command": "exit 0", "after": "echo inline-script-secret >&2; exit 1"}}}
	if _, err := s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	req.Packages = map[string]PackageInput{"domestic": {Path: path, PackageName: parsed.Info.PackageName}}
	req.Stores = []string{"script.before", "script.after"}
	req.Bindings = map[string]string{"script.before": "domestic", "script.after": "domestic"}
	id, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	pre := waitJob(t, s, id)
	live := pre.Request
	live.DryRun = false
	live.PreflightID = id
	id, err = s.Start(live)
	if err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, s, id)
	if j.State != "partial_failed" {
		t.Fatal(j)
	}
	for _, a := range j.Attempts {
		if len(a.HookWarnings) != 1 || strings.Contains(a.Error, "inline-script-secret") {
			t.Fatal("script output leaked or warning missing", a)
		}
		if a.Store == "script.after" && a.State != "succeeded" {
			t.Fatal("after-hook error discarded successful submission")
		}
	}
}

func TestDesktopPublishIgnoresListingInPreflightAndSubmission(t *testing.T) {
	s, _, req := fixture(t)
	engine := &fakeEngine{}
	s.engine = engine
	image := filepath.Join(t.TempDir(), "icon.png")
	if err := os.WriteFile(image, []byte("image-v1"), 0600); err != nil {
		t.Fatal(err)
	}
	req.Listing = &listing.File{Fields: listing.Fields{Icon: image}}
	id, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	pre := waitJob(t, s, id)
	if pre.State != "succeeded" || pre.Request.Listing != nil {
		t.Fatal("desktop preflight retained listing", pre)
	}
	if err := os.WriteFile(image, []byte("image-v2"), 0600); err != nil {
		t.Fatal(err)
	}
	live := pre.Request
	// A stale client may still send historical fields; these must not reach the core.
	live.Listing = req.Listing
	live.DryRun = false
	live.PreflightID = id
	id, err = s.Start(live)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, s, id); j.State != "succeeded" || j.Request.Listing != nil {
		t.Fatal("desktop submission retained listing", j)
	}
	for _, call := range engine.calls {
		if call.Listing != nil {
			t.Fatal("desktop passed disabled listing to core")
		}
	}
}

func TestYAMLConfigurationImportIsRejected(t *testing.T) {
	s, _, _ := fixture(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "apkgo.yaml")
	if err := os.WriteFile(filepath.Join(dir, "sa.json"), []byte(`{"private_key":"local-body"}`), 0600); err != nil {
		t.Fatal(err)
	}
	yaml := "hooks:\n  before: exit 0\nstores:\n  googleplay.first:\n    json_key_file: sa.json\n    package_name: com.old\n    timeout: 5m\n  googleplay.second:\n    json_key_file: sa.json\n"
	if err := os.WriteFile(path, []byte(yaml), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APKGO_GOOGLEPLAY_JSON_KEY_FILE", "must-not-merge")
	before, _ := s.ListProfiles()
	if count, err := s.ImportProfiles(path); err == nil || count != 0 {
		t.Fatal("YAML import accepted", count, err)
	}
	after, _ := s.ListProfiles()
	if len(after) != len(before) {
		t.Fatal("failed YAML import wrote profile")
	}
}

func TestLegacyIndependentAuditIsNotAttributedToSubmission(t *testing.T) {
	s, p, _ := fixture(t)
	s.engine = &auditTestEngine{query: func(_ context.Context, name string, _ map[string]string, q store.AuditQuery) (store.AuditResult, bool) {
		if q.Package != "com.independent" {
			t.Error(q)
		}
		return store.AuditResult{Store: name, State: store.AuditApproved, Detail: "current only"}, true
	}}
	id := restoreLegacyAudit(t, s, p, "com.independent", true)
	s.StartAuditMonitor(time.Hour)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		j, _ := s.GetJob(id)
		r := j.Attempts[0].Review
		if r.CheckedAt != "" {
			if j.Kind != "audit" || r.Scope != "application" || r.State != "approved" || r.Watching {
				t.Fatal(j)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("independent query did not run")
}

func TestDemoListingReadUsesNoRealNetworkAndReturnsReusableFields(t *testing.T) {
	s, p, _ := fixture(t)
	s.engine = demoEngine{}
	p.Channels = []Channel{{Store: "huawei.one", Credentials: map[string]string{"client_id": "DEMO", "client_secret": "DEMO"}}, {Store: "googleplay.two"}}
	if _, err := s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	id, err := s.StartListing(p.ID, "com.demo", []string{"huawei.one", "googleplay.two"})
	if err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, s, id)
	if j.State != "succeeded" || j.ListingResult == nil || len(j.ListingResult.Stores) != 2 {
		t.Fatal(j)
	}
	for _, row := range j.ListingResult.Stores {
		if row.Store == "huawei.one" && (!row.Supported || row.Fields.Brief == "") {
			t.Fatal(row)
		}
		if row.Store == "googleplay.two" && row.Supported {
			t.Fatal("demo invented unsupported reader")
		}
	}
}
