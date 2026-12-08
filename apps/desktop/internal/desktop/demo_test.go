package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func demoFixture(t *testing.T, emit func(string, any)) *Service {
	t.Helper()
	repository, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewDemoService(t.TempDir(), repository, emit)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	s.engine = demoEngine{delay: 10 * time.Millisecond}
	return s
}

func TestDemoSeedsValidPackagesAndPreservesEdits(t *testing.T) {
	s := demoFixture(t, nil)
	profiles, err := s.ListProfiles()
	if err != nil || len(profiles) != 3 {
		t.Fatal(profiles, err)
	}
	jobs := s.ListJobs()
	if len(jobs) != 5 {
		t.Fatal(jobs)
	}
	packages := jobs[0].Request.Packages
	if packages["domestic"].PackageName == packages["overseas"].PackageName {
		t.Fatal("demo must cover differing domestic and overseas package names")
	}
	for _, pkg := range packages {
		info, err := s.ParsePackage(pkg.Path)
		if err != nil || info.Info.PackageName != pkg.PackageName {
			t.Fatal("demo APK does not parse", info, err)
		}
	}
	p, _ := s.EditProfile("demo-profile-success")
	p.Name = "【演示】用户已编辑"
	p.Channels[0].Credentials["client_secret"] = "EDITED_DEMO"
	if _, err := s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	repository, _ := filepath.Abs("../../../..")
	if err := s.seedDemo(repository); err != nil {
		t.Fatal(err)
	}
	edited, _ := s.EditProfile(p.ID)
	if edited.Name != p.Name || edited.Channels[0].Credentials["client_secret"] != "EDITED_DEMO" {
		t.Fatal("seed overwrote user edits", edited)
	}
	jobs = s.ListJobs()
	if len(jobs) != 5 {
		t.Fatal("seed duplicated history", jobs)
	}
}

func TestDemoPreflightReportsProgressWithoutHistory(t *testing.T) {
	s, _, req := fixture(t)
	s.engine = demoEngine{delay: time.Millisecond}
	id, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, s, id)
	if j.State != "succeeded" {
		t.Fatal(j.State, j.Error)
	}
	for _, attempt := range j.Attempts {
		if attempt.State != "succeeded" || attempt.Phase != "publishing" {
			t.Fatalf("preflight progress missing for %s: %+v", attempt.Store, attempt)
		}
	}
	if page := s.QueryHistory(HistoryQuery{}); page.Total != 0 {
		t.Fatal("preflight appeared in history", page)
	}
}

func TestDemoProgressFailureRetryAndCredentialCleanup(t *testing.T) {
	var progress atomic.Int64
	s := demoFixture(t, func(name string, payload any) {
		if name == "job.progress" && payload.(ProgressEvent).Bytes > 0 {
			progress.Add(1)
		}
	})
	seeded, _ := s.GetJob("demo-job-partial_failed")
	req := seeded.Request
	req.DryRun = true
	preID, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	if pre := waitJob(t, s, preID); pre.State != "succeeded" {
		t.Fatal(pre)
	}
	req.DryRun, req.PreflightID = false, preID
	liveID, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	live := waitJob(t, s, liveID)
	if live.State != "partial_failed" || live.Attempts[0].State != "succeeded" || live.Attempts[1].State != "failed" || live.Attempts[2].State != "succeeded" {
		t.Fatal("wrong simulated store results", live)
	}
	review := live.Attempts[0].Review
	if review == nil || s.auditInterval != 5*time.Second {
		t.Fatal("demo audit was not enabled with the five-second interval", review, s.auditInterval)
	}
	due, err := time.Parse(time.RFC3339Nano, review.NextCheckAt)
	if err != nil || due.After(time.Now()) {
		t.Fatal("demo did not schedule the first check immediately", due, err)
	}
	if progress.Load() == 0 {
		t.Fatal("no simulated byte progress emitted")
	}
	p, _ := s.EditProfile(req.ProfileID)
	p.Channels[1].Credentials["private_key"] = "DEMO_OK"
	if _, err := s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	retryID, err := s.Retry(liveID, []string{"xiaomi"})
	if err != nil {
		t.Fatal(err)
	}
	retry := waitJob(t, s, retryID)
	if retry.State != "succeeded" {
		t.Fatal(retry)
	}
	confirmed := retry.Request
	confirmed.DryRun, confirmed.PreflightID = false, retryID
	id, err := s.Start(confirmed)
	if err != nil {
		t.Fatal(err)
	}
	if final := waitJob(t, s, id); final.State != "succeeded" || len(final.Attempts) != 1 || final.ParentID != liveID {
		t.Fatal("simulated retry failed", final)
	}
	files, err := os.ReadDir(filepath.Join(s.dir, "credentials-temp"))
	if err != nil || len(files) != 0 {
		t.Fatal("demo leaked temporary credentials", files, err)
	}
	jobs := s.ListJobs()
	for _, job := range jobs {
		if strings.Contains(job.Error, "DEMO_SECRET_NOT_REAL") {
			t.Fatal("credential leaked in demo history")
		}
	}
}

func TestDemoDiagnosisAndCancellation(t *testing.T) {
	s := demoFixture(t, nil)
	id, err := s.Diagnose("demo-profile-mixed", "xiaomi")
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, s, id); j.State != "failed" || !strings.Contains(j.Attempts[0].Error, "模拟") {
		t.Fatal("demo diagnosis did not report the invalid credential", j)
	}
	seeded, _ := s.GetJob("demo-job-succeeded")
	req := seeded.Request
	req.DryRun = true
	id, err = s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, s, id); j.State != "succeeded" {
		t.Fatal(j)
	}
	req.DryRun, req.PreflightID = false, id
	s.engine = demoEngine{delay: time.Second}
	id, err = s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Cancel(id); err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, s, id); j.State != "cancelled" {
		t.Fatal(j)
	}
}
