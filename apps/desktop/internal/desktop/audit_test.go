package desktop

import (
	"context"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KevinGong2013/apkgo/v4/pkg/store"
)

type auditTestEngine struct {
	fakeEngine
	versionEcho bool
	query       func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool)
}

// Restore an existing database record; production no longer creates independent audit jobs.
func restoreLegacyAudit(t *testing.T, s *Service, p Profile, pkg string, watch bool) string {
	t.Helper()
	req := PublishRequest{
		ProfileID: p.ID, Stores: []string{"desktopcn"},
		Packages: map[string]PackageInput{"domestic": {PackageName: pkg}},
		Bindings: map[string]string{"desktopcn": "domestic"}, TimeoutSeconds: 600,
	}
	j := Job{ID: "legacy-audit", ProfileName: p.Name, Kind: "audit", State: "queued", CreatedAt: now(), Request: req,
		Attempts: []Attempt{{Store: "desktopcn", Region: "domestic", State: "succeeded", Review: &ReviewStatus{Scope: "application", State: "pending", Pending: true, Watching: watch, NextCheckAt: now()}}}}
	if err := s.db.saveJob(j); err != nil {
		t.Fatal(err)
	}
	s.jobs[j.ID] = &j
	return j.ID
}

func (e *auditTestEngine) QueryAudit(ctx context.Context, name string, cfg map[string]string, q store.AuditQuery) (store.AuditResult, bool) {
	r, supported := e.query(ctx, name, cfg, q)
	if e.versionEcho && supported && r.Error == "" && r.VersionName == "" && r.VersionCode == 0 {
		r.VersionName, r.VersionCode = q.VersionName, q.VersionCode
	}
	return r, supported
}

func auditFixture(t *testing.T, query func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool)) (*Service, string) {
	t.Helper()
	s, _, req := fixture(t)
	s.auditInitialDelay = 0
	return s, submitForAudit(t, s, req, query)
}

func submitForAudit(t *testing.T, s *Service, req PublishRequest, query func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool)) string {
	t.Helper()
	req.Stores = []string{"desktopcn"}
	s.engine = &auditTestEngine{query: query, versionEcho: true}
	pre, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, s, pre); j.State != "succeeded" || j.Attempts[0].Review != nil {
		t.Fatal("preflight must not start review monitoring", j)
	}
	req.DryRun, req.PreflightID = false, pre
	id, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, s, id); j.State != "succeeded" || j.Attempts[0].Review == nil || !j.Attempts[0].Review.Watching {
		t.Fatal("successful submission must initialize monitoring", j)
	}
	// These fixtures stand for a parsed submission whose version can be checked.
	if err := s.mutate(id, func(j *Job) {
		j.Attempts[0].VersionCode, j.Attempts[0].VersionName = 100, "1.0"
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func waitReview(t *testing.T, s *Service, id string, predicate func(ReviewStatus) bool) ReviewStatus {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		j, err := s.GetJob(id)
		if err != nil {
			t.Fatal(err)
		}
		if r := j.Attempts[0].Review; r != nil && predicate(*r) {
			return *r
		}
		time.Sleep(5 * time.Millisecond)
	}
	j, _ := s.GetJob(id)
	t.Fatalf("review timed out: %+v", j.Attempts[0].Review)
	return ReviewStatus{}
}

func TestProductionAuditScheduleAndManualRefresh(t *testing.T) {
	s, _, req := fixture(t)
	submittingAt := time.Now()
	var calls atomic.Int64
	id := submitForAudit(t, s, req, func(ctx context.Context, name string, cfg map[string]string, q store.AuditQuery) (store.AuditResult, bool) {
		if calls.Add(1) == 1 {
			return store.AuditResult{State: store.AuditReviewing}, true
		}
		return store.AuditResult{Error: "store temporarily unavailable"}, true
	})
	saved, err := s.db.jobs()
	if err != nil {
		t.Fatal(err)
	}
	var firstDue string
	for _, job := range saved {
		if job.ID == id {
			firstDue = job.Attempts[0].Review.NextCheckAt
		}
	}
	due, err := time.Parse(time.RFC3339Nano, firstDue)
	if err != nil || due.Before(submittingAt.Add(4*time.Hour)) || due.After(time.Now().Add(4*time.Hour)) {
		t.Fatalf("initial check was not persisted for four hours after submission: %v, %v", due, err)
	}
	if work := s.nextAudit(); work != nil {
		t.Fatalf("picked a scheduled check before it was due: %+v", work)
	}

	s.StartAuditMonitor(0)
	for tick, ready := range []func(ReviewStatus) bool{
		func(r ReviewStatus) bool { return r.State == "reviewing" },
		func(r ReviewStatus) bool { return r.Failures == 1 },
	} {
		if err := s.RefreshAudit(id, "desktopcn"); err != nil {
			t.Fatal(err)
		}
		r := waitReview(t, s, id, ready)
		checked, checkedErr := time.Parse(time.RFC3339Nano, r.CheckedAt)
		next, nextErr := time.Parse(time.RFC3339Nano, r.NextCheckAt)
		if checkedErr != nil || nextErr != nil || next.Before(checked.Add(time.Hour)) || next.After(time.Now().Add(time.Hour)) {
			t.Fatalf("check %d did not queue the next automatic check in one hour: %+v", tick+1, r)
		}
	}
}

func TestAuditAutomaticPollingAndTerminalStop(t *testing.T) {
	var calls atomic.Int64
	s, id := auditFixture(t, func(ctx context.Context, name string, cfg map[string]string, q store.AuditQuery) (store.AuditResult, bool) {
		state := store.AuditReviewing
		if calls.Add(1) >= 2 {
			state = store.AuditApproved
		}
		return store.AuditResult{Store: name, State: state}, true
	})
	s.StartAuditMonitor(10 * time.Millisecond)
	r := waitReview(t, s, id, func(r ReviewStatus) bool { return r.State == "approved" })
	if r.Watching || r.Pending || r.Checking || r.NextCheckAt != "" || calls.Load() != 2 {
		t.Fatal("terminal review did not stop", r, calls.Load())
	}
	j, _ := s.GetJob(id)
	if j.State != "succeeded" || j.Attempts[0].State != "succeeded" {
		t.Fatal("review changed upload outcome", j)
	}
}

func TestAuditUsesSubmissionHintsAndCurrentCredentialsWithoutAPK(t *testing.T) {
	var checked atomic.Bool
	s, id := auditFixture(t, func(ctx context.Context, name string, cfg map[string]string, q store.AuditQuery) (store.AuditResult, bool) {
		body, err := os.ReadFile(cfg["json_key_file"])
		checked.Store(err == nil && string(body) == "test-json-body" && cfg["token"] == "current-secret" && q.Package == "com.cn" && q.ExternalID == "release-123" && q.VersionCode == 42 && q.VersionName == "1.2.3")
		return store.AuditResult{State: store.AuditApproved, VersionCode: 42, VersionName: "1.2.3"}, true
	})
	j, _ := s.GetJob(id)
	p, _ := s.EditProfile(j.Request.ProfileID)
	p.Channels[0].Credentials["token"] = "current-secret"
	p.Channels[0].Credentials["json_key_file"] = "test-json-body"
	if _, err := s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(j.Request.Packages["domestic"].Path); err != nil {
		t.Fatal(err)
	}
	if err := s.mutate(id, func(j *Job) {
		j.Attempts[0].ExternalID = "release-123"
		j.Attempts[0].VersionCode, j.Attempts[0].VersionName = 42, "1.2.3"
	}); err != nil {
		t.Fatal(err)
	}
	s.StartAuditMonitor(time.Hour)
	waitReview(t, s, id, func(r ReviewStatus) bool { return r.State == "approved" })
	if !checked.Load() {
		t.Fatal("query lost package, submission/version hints, or current credentials")
	}
	entries, err := os.ReadDir(s.dir + "/credentials-temp")
	if err != nil || len(entries) != 0 {
		t.Fatal("audit temporary credential leaked", entries, err)
	}
}

func TestAuditFailureRedactsBacksOffAndPreservesLastState(t *testing.T) {
	var calls atomic.Int64
	s, id := auditFixture(t, func(ctx context.Context, name string, cfg map[string]string, q store.AuditQuery) (store.AuditResult, bool) {
		if calls.Add(1) == 1 {
			return store.AuditResult{State: store.AuditReviewing, Detail: "审核中"}, true
		}
		return store.AuditResult{Error: "rejected cn-secret"}, true
	})
	s.StartAuditMonitor(time.Minute)
	waitReview(t, s, id, func(r ReviewStatus) bool { return r.State == "reviewing" })
	if err := s.RefreshAudit(id, "desktopcn"); err != nil {
		t.Fatal(err)
	}
	r := waitReview(t, s, id, func(r ReviewStatus) bool { return r.Failures == 1 && !r.Checking })
	if r.State != "reviewing" || !r.Watching || strings.Contains(r.Error, "cn-secret") || !strings.Contains(r.Error, "[已隐藏]") {
		t.Fatal("failure overwrote state or leaked credentials", r)
	}
	next, err := time.Parse(time.RFC3339Nano, r.NextCheckAt)
	if err != nil || time.Until(next) < 110*time.Second {
		t.Fatal("missing backoff", r, err)
	}
}

func TestAuditStopCancelsAndDiscardsStaleResultThenResumes(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	var calls atomic.Int64
	s, id := auditFixture(t, func(ctx context.Context, name string, cfg map[string]string, q store.AuditQuery) (store.AuditResult, bool) {
		if calls.Add(1) == 1 {
			close(started)
			<-ctx.Done()
			close(stopped)
		}
		return store.AuditResult{State: store.AuditApproved}, true
	})
	s.StartAuditMonitor(time.Hour)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("query did not start")
	}
	if err := s.SetAuditWatching(id, "desktopcn", false); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("stop did not cancel query context")
	}
	r := waitReview(t, s, id, func(r ReviewStatus) bool { return !r.Watching && !r.Checking })
	if r.State != "pending" || r.NextCheckAt != "" {
		t.Fatal("stale response replaced stopped state", r)
	}
	if err := s.SetAuditWatching(id, "desktopcn", true); err != nil {
		t.Fatal(err)
	}
	waitReview(t, s, id, func(r ReviewStatus) bool { return r.State == "approved" })
}

func TestAuditUnsupportedAndWrongVersion(t *testing.T) {
	for _, unsupported := range []bool{false, true} {
		t.Run(map[bool]string{true: "unsupported", false: "wrong-version"}[unsupported], func(t *testing.T) {
			s, id := auditFixture(t, func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool) {
				return store.AuditResult{State: store.AuditApproved, VersionCode: 200}, !unsupported
			})
			s.mutate(id, func(j *Job) { j.Attempts[0].VersionCode = 100 })
			s.StartAuditMonitor(time.Hour)
			r := waitReview(t, s, id, func(r ReviewStatus) bool { return r.CheckedAt != "" && !r.Checking })
			if unsupported {
				if r.State != "unsupported" || r.Watching {
					t.Fatal(r)
				}
			} else if r.State != "unknown" || !r.Watching || !strings.Contains(r.Detail, "其他版本") {
				t.Fatal("approved wrong version", r)
			}
		})
	}
}

func TestAuditHistoryRestoreAndManualRefreshDoesNotResumeStoppedWatch(t *testing.T) {
	s, id := auditFixture(t, func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool) {
		return store.AuditResult{State: store.AuditReviewing}, true
	})
	s.StartAuditMonitor(time.Hour)
	waitReview(t, s, id, func(r ReviewStatus) bool { return r.State == "reviewing" })
	s.SetAuditWatching(id, "desktopcn", false)
	if err := s.RefreshAudit(id, "desktopcn"); err != nil {
		t.Fatal(err)
	}
	r := waitReview(t, s, id, func(r ReviewStatus) bool { return !r.Pending && !r.Checking })
	if r.Watching || r.NextCheckAt != "" {
		t.Fatal("manual refresh resumed watch", r)
	}
	// Load the persisted state through the same startup path used after restart.
	reloaded, err := NewService(s.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Close()
	j, _ := reloaded.GetJob(id)
	if j.Attempts[0].Review.Watching || j.Attempts[0].Review.State != "reviewing" || j.Attempts[0].Review.Checking {
		t.Fatal("stopped watch lost on reload", j)
	}
	// Pending watches are durable as well.
	s.SetAuditWatching(id, "desktopcn", true)
	waitReview(t, s, id, func(r ReviewStatus) bool { return r.Watching && r.State == "reviewing" && !r.Pending })
	jobs, err := s.db.jobs()
	if err != nil {
		t.Fatal(err)
	}
	for _, saved := range jobs {
		if saved.ID == id && !saved.Attempts[0].Review.Watching {
			t.Fatal("active watch not persisted")
		}
	}
	// Simulate exit during a pending query, then let a new service automatically resume it.
	s.auditStop()
	s.auditWG.Wait()
	if err := s.mutate(id, func(j *Job) {
		j.Attempts[0].Review.Watching = true
		j.Attempts[0].Review.Checking = true
		j.Attempts[0].Review.NextCheckAt = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	}); err != nil {
		t.Fatal(err)
	}
	resumed, err := NewService(s.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resumed.Close()
	resumed.engine = &auditTestEngine{versionEcho: true, query: func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool) {
		return store.AuditResult{State: store.AuditApproved}, true
	}}
	resumed.StartAuditMonitor(time.Minute)
	waitReview(t, resumed, id, func(r ReviewStatus) bool { return r.State == "approved" && !r.Watching })
}

func TestAuditCloseCancelsWorkerBeforeClosingDatabase(t *testing.T) {
	s, err := NewService(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			s.Close()
		}
	}()
	pid, err := s.SaveProfile(Profile{Name: "审核退出测试", Channels: []Channel{{Store: "desktopcn", Credentials: map[string]string{}}}})
	if err != nil {
		t.Fatal(err)
	}
	j := Job{ID: "audit-close-test", Kind: "publish", State: "succeeded", CreatedAt: now(), Request: PublishRequest{ProfileID: pid, Packages: map[string]PackageInput{"domestic": {PackageName: "com.cn"}}}, Attempts: []Attempt{{Store: "desktopcn", Region: "domestic", State: "succeeded", Review: &ReviewStatus{State: "pending", Watching: true, NextCheckAt: now()}}}}
	if err := s.db.saveJob(j); err != nil {
		t.Fatal(err)
	}
	s.jobs[j.ID] = &j
	url, started, cancelled := blockingAuditServer(t)
	s.engine = &auditTestEngine{query: func(ctx context.Context, _ string, _ map[string]string, _ store.AuditQuery) (store.AuditResult, bool) {
		return runAuditProcess(ctx, testAuditCommand(t, ctx, url, ""), auditWorkerRequest{Store: "desktop-worker-blocked"})
	}}
	s.StartAuditMonitor(time.Minute)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("audit worker did not start")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	closed = true
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("database closed before worker cancelled")
	}
}

func TestAuditVersionNameMismatchDoesNotClaimApproval(t *testing.T) {
	s, id := auditFixture(t, func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool) {
		return store.AuditResult{State: store.AuditApproved, VersionName: "2.0"}, true
	})
	s.mutate(id, func(j *Job) { j.Attempts[0].VersionName = "1.0" })
	s.StartAuditMonitor(time.Hour)
	r := waitReview(t, s, id, func(r ReviewStatus) bool { return r.CheckedAt != "" })
	if r.State != "unknown" || !r.Watching {
		t.Fatal("claimed approval for another version", r)
	}
}

func TestUnversionedApplicationStateDoesNotResolveTask(t *testing.T) {
	for _, state := range []store.AuditState{store.AuditApproved, store.AuditRejected, store.AuditWithdrawn} {
		t.Run(string(state), func(t *testing.T) {
			s, id := auditFixture(t, func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool) {
				return store.AuditResult{State: state, Detail: "当前应用说明"}, true
			})
			s.engine.(*auditTestEngine).versionEcho = false
			s.StartAuditMonitor(time.Hour)
			r := waitReview(t, s, id, func(r ReviewStatus) bool { return r.CheckedAt != "" })
			if r.State != "unknown" || r.Scope != "application" || r.ApplicationState != string(state) || r.ApplicationDetail != "当前应用说明" || !r.Watching || r.NextCheckAt == "" {
				t.Fatal("application state wrongly attributed to this submission", r)
			}
			j, _ := s.GetJob(id)
			if j.State != "succeeded" || j.Attempts[0].State != "succeeded" {
				t.Fatal("unverified review changed upload result", j)
			}
		})
	}
}

func TestHonorSubmissionIDVerifiesReviewWithoutVersion(t *testing.T) {
	a := Attempt{Store: "honor", ExternalID: "release-123", VersionCode: 100, Review: &ReviewStatus{Watching: true}}
	applyReviewResult(&a, store.AuditResult{State: store.AuditRejected, Detail: "审核驳回"})
	if a.Review.Scope != "submission" || a.Review.State != "rejected" || a.Review.ApplicationState != "" {
		t.Fatal("pinned Honor review lost attribution", a.Review)
	}
	a.Store = "tencent"
	applyReviewResult(&a, store.AuditResult{State: store.AuditApproved})
	if a.Review.Scope != "application" || a.Review.State != "unknown" {
		t.Fatal("ignored external ID was considered proof", a.Review)
	}
}

func TestOldUnverifiedReviewCacheCorrectedOnStartup(t *testing.T) {
	s, id := auditFixture(t, nil)
	if err := s.mutate(id, func(j *Job) {
		j.Attempts[0].Review = &ReviewStatus{State: "approved", Detail: "旧缓存通过", Watching: false, CheckedAt: now()}
	}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewService(s.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Close()
	j, _ := reloaded.GetJob(id)
	r := j.Attempts[0].Review
	if r.State != "unknown" || r.Scope != "application" || r.ApplicationState != "approved" || r.Watching {
		t.Fatal("cached unverified approval retained or stopped watch resumed", r)
	}
	jobs, err := reloaded.db.jobs()
	if err != nil {
		t.Fatal(err)
	}
	for _, saved := range jobs {
		if saved.ID == id && (saved.Attempts[0].Review.State != "unknown" || saved.Attempts[0].Review.Scope != "application") {
			t.Fatal("cache correction not persisted", saved)
		}
	}
}

func TestTencentCompletedApplicationWatchStopsOnRestart(t *testing.T) {
	s, id := auditFixture(t, nil)
	if err := s.mutate(id, func(j *Job) {
		a := &j.Attempts[0]
		a.Store = "tencent"
		a.Review = &ReviewStatus{State: "unknown", Scope: "application", ApplicationState: "approved",
			Watching: true, CheckedAt: now(), NextCheckAt: time.Now().Add(time.Hour).Format(time.RFC3339Nano)}
	}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewService(s.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Close()
	j, err := reloaded.GetJob(id)
	if err != nil {
		t.Fatal(err)
	}
	r := j.Attempts[0].Review
	if r.Watching || r.NextCheckAt != "" || r.ApplicationState != "approved" || r.State != "unknown" {
		t.Fatal("cached application approval did not stop polling", r)
	}
}
