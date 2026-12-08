package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/KevinGong2013/apkgo/v4/pkg/listing"
	"github.com/KevinGong2013/apkgo/v4/pkg/store"
)

func historyJob(id, parent, date string, states ...string) *Job {
	j := &Job{ID: id, ParentID: parent, Kind: "publish", State: "succeeded", CreatedAt: date, ProfileName: "测试配置", Request: PublishRequest{ProfileID: "p", Packages: map[string]PackageInput{"domestic": {PackageName: "com.cn", Path: "SECRET_PATH"}}, Stores: []string{}, Notes: "SECRET_NOTES"}, Attempts: []Attempt{}}
	for i, state := range states {
		name := fmt.Sprintf("store%d", i)
		j.Request.Stores = append(j.Request.Stores, name)
		j.Attempts = append(j.Attempts, Attempt{Store: name, Account: name, Region: "domestic", State: state})
	}
	return j
}

func TestMigrationDeletesOnlyStandalonePreflights(t *testing.T) {
	s, _, _ := fixture(t)
	if _, err := s.db.db.Exec("PRAGMA user_version=3"); err != nil {
		t.Fatal(err)
	}
	const date = "2026-10-19T01:00:00Z"
	for _, state := range []string{"running", "succeeded", "failed", "cancelled", "interrupted"} {
		check := historyJob(state, "", date, state)
		check.Request.DryRun, check.State = true, state
		if err := s.db.saveJob(*check); err != nil {
			t.Fatal(err)
		}
	}
	initial := historyJob("initial", "", date, "succeeded")
	initial.Request.DryRun = true
	publication := historyJob("live", "", "2026-10-19T02:00:00Z", "failed")
	publication.Request.PreflightID = initial.ID
	retry := historyJob("retry", publication.ID, "2026-10-19T03:00:00Z", "succeeded")
	retry.Request.DryRun = true
	diagnosis := historyJob("diagnosis", "", date, "failed")
	diagnosis.Kind = "diagnose"
	for _, j := range []*Job{initial, publication, retry, diagnosis} {
		if err := s.db.saveJob(*j); err != nil {
			t.Fatal(err)
		}
	}
	reloaded, err := NewService(s.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Close()
	rows, err := reloaded.db.jobs()
	if err != nil || len(rows) != 4 {
		t.Fatalf("expected only the publication, its checks, and diagnosis in SQLite: %v, %v", rows, err)
	}
	for _, j := range []*Job{initial, publication, retry, diagnosis} {
		if _, err = reloaded.GetJob(j.ID); err != nil {
			t.Fatalf("migration removed %s: %v", j.ID, err)
		}
	}
	page := reloaded.QueryHistory(HistoryQuery{Quick: "confirm"})
	if page.Total != 1 || page.Items[0].ID != initial.ID || page.Items[0].PreflightID != retry.ID {
		t.Fatalf("migration broke publication grouping or retry confirmation: %+v", page)
	}
}

func TestHistoryAggregatesLatestFormalPerAccountAndFiltersSameOutcome(t *testing.T) {
	s, _, _ := fixture(t)
	original := historyJob("original", "", "2026-10-18T01:00:00Z", "succeeded", "failed", "failed")
	original.State = "partial_failed"
	retry := historyJob("retry", "original", "2026-10-19T01:00:00Z")
	retry.Attempts = []Attempt{{Store: "store1", Region: "domestic", State: "succeeded"}}
	s.jobs[original.ID] = original
	s.jobs[retry.ID] = retry
	page := s.QueryHistory(HistoryQuery{})
	if page.Total != 1 || page.Items[0].State != "partial_failed" || len(page.Items[0].Accounts) != 3 {
		t.Fatal(page)
	}
	h := page.Items[0]
	if h.Accounts[0].Attempt.Store != "store2" || h.Accounts[0].Attempt.State != "failed" {
		t.Fatal("unresolved account must be first", h)
	}
	if s.QueryHistory(HistoryQuery{State: "succeeded"}).Total != 0 || s.QueryHistory(HistoryQuery{State: "partial_failed"}).Total != 1 {
		t.Fatal("filter disagrees with summary")
	}
	pre := historyJob("pre", "original", "2026-10-19T02:00:00Z", "succeeded")
	pre.Request.DryRun = true
	s.jobs[pre.ID] = pre
	page = s.QueryHistory(HistoryQuery{Quick: "confirm"})
	if page.Total != 1 || page.Items[0].State != "partial_failed" || page.Items[0].PreflightID != "pre" {
		t.Fatal("preflight overwrote actual submission", page)
	}
	data, _ := json.Marshal(page)
	if strings.Contains(string(data), "SECRET_") {
		t.Fatal("heavy parameters crossed summary bridge", string(data))
	}
	details, err := s.HistoryDetails("original")
	if err != nil || len(details) != 3 || details[2].Request.Notes != "SECRET_NOTES" {
		t.Fatal(details, err)
	}
}
func TestHistoryPaginationSearchLegacyAndCorruptParents(t *testing.T) {
	s, _, _ := fixture(t)
	for i := 0; i < 45; i++ {
		id := fmt.Sprintf("j-%02d", i)
		j := historyJob(id, "", fmt.Sprintf("2026-10-%02dT01:00:00Z", 1+i%19), "succeeded")
		s.jobs[id] = j
	}
	legacy := historyJob("legacy", "", "2026-10-19T03:00:00Z")
	legacy.Kind = "listing"
	s.jobs[legacy.ID] = legacy
	page := s.QueryHistory(HistoryQuery{Limit: 20, Offset: 20})
	if page.Total != 45 || len(page.Items) != 20 {
		t.Fatal(page)
	}
	last := s.QueryHistory(HistoryQuery{Limit: 20, Offset: 40})
	if len(last.Items) != 5 {
		t.Fatal(last)
	}
	if s.QueryHistory(HistoryQuery{Keyword: "COM.CN"}).Total != 45 || s.QueryHistory(HistoryQuery{Kind: "other"}).Total != 1 {
		t.Fatal("search or legacy visibility broken")
	}
	a := historyJob("a", "b", "bad", "failed")
	b := historyJob("b", "a", "bad", "failed")
	s.jobs[a.ID] = a
	s.jobs[b.ID] = b
	if historyRoot(a, s.jobs) != historyRoot(b, s.jobs) {
		t.Fatal("cyclic roots inconsistent")
	}
	if _, err := s.HistoryDetails("missing"); err == nil {
		t.Fatal("missing group accepted")
	}
	_ = s.QueryHistory(HistoryQuery{From: "2026-10-01", Offset: -20}) // Must not panic on a malformed legacy date.
}

func TestHistoryRetainsCurrentOperationWithoutChangingFilteredTotals(t *testing.T) {
	s, _, _ := fixture(t)
	j := historyJob("current", "", "2026-10-19T01:00:00Z", "running")
	j.State = "running"
	s.jobs[j.ID] = j
	page := s.QueryHistory(HistoryQuery{Quick: "confirm", KeepID: j.ID})
	if page.Total != 0 || len(page.Items) != 0 || page.Retained == nil || page.Retained.ActiveID != j.ID {
		t.Fatal("current operation disappeared from filter", page)
	}
	page = s.QueryHistory(HistoryQuery{KeepID: j.ID})
	if page.Total != 1 || len(page.Items) != 1 || page.Retained != nil {
		t.Fatal("retained task duplicated or changed total", page)
	}
	page = s.QueryHistory(HistoryQuery{Quick: "confirm"})
	if page.Retained != nil {
		t.Fatal("manual filter change kept old task")
	}
}
func TestAuditQueryExecutionIsNotCompletedBeforeNetworkAndFailureIsSeparate(t *testing.T) {
	s, p, _ := fixture(t)
	started, release := make(chan struct{}), make(chan struct{})
	s.engine = &auditTestEngine{query: func(ctx context.Context, _ string, _ map[string]string, _ store.AuditQuery) (store.AuditResult, bool) {
		close(started)
		select {
		case <-ctx.Done():
		case <-release:
		}
		return store.AuditResult{Error: "network failure"}, true
	}}
	id := restoreLegacyAudit(t, s, p, "com.query", false)
	s.StartAuditMonitor(time.Hour)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("query did not start")
	}
	j, _ := s.GetJob(id)
	if j.State != "running" || j.FinishedAt != "" {
		t.Fatal("query prematurely completed", j)
	}
	if s.Active() {
		t.Fatal("audit blocked publication")
	}
	close(release)
	waitReview(t, s, id, func(r ReviewStatus) bool { return r.CheckedAt != "" })
	j, _ = s.GetJob(id)
	if j.State != "failed" || j.Attempts[0].State != "succeeded" || j.FinishedAt == "" {
		t.Fatal("execution not separate from audit target", j)
	}
	page := s.QueryHistory(HistoryQuery{Kind: "audit", Quick: "attention"})
	if page.Total != 1 || page.Items[0].State != "failed" {
		t.Fatal(page)
	}
	if s.QueryHistory(HistoryQuery{}).Total != 0 || s.QueryHistory(HistoryQuery{Kind: "other"}).Total != 1 {
		t.Fatal("legacy independent query should only appear in other records")
	}
}
func TestWorkspaceOnlyReturnsTrackedAndActiveJobs(t *testing.T) {
	s, _, _ := fixture(t)
	for i := 0; i < 40; i++ {
		id := fmt.Sprint(i)
		s.jobs[id] = historyJob(id, "", "2026-10-19T01:00:00Z", "succeeded")
	}
	s.active = "2"
	if len(s.WorkspaceJobs([]string{"1"})) != 2 {
		t.Fatal("workspace downloaded all history")
	}
	s.active = ""
}
func TestHistoryReviewRefreshDoesNotReorderCompletedTasks(t *testing.T) {
	s, _, _ := fixture(t)
	old := historyJob("old", "", "2026-10-18T01:00:00Z", "succeeded")
	old.Kind = "audit"
	old.Attempts[0].Review = &ReviewStatus{CheckedAt: "2026-10-19T01:00:00Z", Checking: true, Watching: true}
	newer := historyJob("new", "", "2026-10-19T01:00:00Z", "succeeded")
	s.jobs[old.ID] = old
	s.jobs[newer.ID] = newer
	page := s.QueryHistory(HistoryQuery{})
	if page.Items[0].ID != "new" {
		t.Fatal("background audit moved old task to top", page)
	}
}

func TestHistoryCancelledQueryAndSupersededWarning(t *testing.T) {
	a := Attempt{State: "succeeded", Review: &ReviewStatus{State: "pending"}}
	if auditQueryState([]Attempt{a}) != "cancelled" {
		t.Fatal("stopped initial query shown as queued")
	}
	original := historyJob("original", "", "2026-10-18T01:00:00Z", "failed")
	original.Error = "old failure"
	retry := historyJob("retry", "original", "2026-10-19T01:00:00Z", "succeeded")
	h := historySummary("original", []*Job{retry, original})
	if h.Warning != "" || h.Attention {
		t.Fatal("superseded failure surfaced as current warning", h)
	}
}

func TestHistoryKeepsReviewReasonsAndHookWarnings(t *testing.T) {
	j := historyJob("submitted", "", "2026-10-19T01:00:00Z", "succeeded")
	j.Attempts[0].HookWarnings = []string{"发布后脚本执行失败（输出未记录）"}
	j.Attempts[0].Review = &ReviewStatus{State: "rejected", Detail: "缺少隐私政策", ApplicationState: "rejected", ApplicationDetail: "当前应用资料不完整"}
	h := historySummary(j.ID, []*Job{j})
	a := h.Accounts[0].Attempt
	if !h.Attention || h.State != "succeeded" || a.State != "succeeded" || len(a.HookWarnings) != 1 || a.Review.Detail != "缺少隐私政策" || a.Review.ApplicationDetail != "当前应用资料不完整" {
		t.Fatal("result/reason lost", h)
	}
	if j.Attempts[0].Review.Detail != "缺少隐私政策" {
		t.Fatal("summary mutated stored review")
	}
}

func TestHistoryRetryPreflightIsSeparateAndSupersededPerAccount(t *testing.T) {
	original := historyJob("original", "", "2026-10-18T01:00:00Z", "failed", "succeeded")
	original.Attempts[0].Error = "旧上传失败"
	pre := historyJob("check", "original", "2026-10-19T01:00:00Z", "failed")
	pre.Request.DryRun = true
	pre.Attempts[0].Error = "新凭证被拒绝"
	pre.Error = "新预检查失败"
	h := historySummary(original.ID, []*Job{pre, original})
	row := h.Accounts[0]
	if row.JobID != original.ID || row.Attempt.Error != "旧上传失败" || row.RetryCheck == nil || row.RetryCheck.JobID != pre.ID || row.RetryCheck.Attempt.Error != "新凭证被拒绝" || !h.Attention || h.Accounts[1].RetryCheck != nil {
		t.Fatal("retry check replaced original result or vanished", h)
	}
	pre.State = "running"
	pre.Attempts[0].State = "running"
	pre.Attempts[0].Phase = "auth"
	h = historySummary(original.ID, []*Job{pre, original})
	if h.ActiveKind != "preflight" || h.Accounts[0].RetryCheck.Attempt.Phase != "auth" {
		t.Fatal("active retry progress missing", h)
	}
	formal := historyJob("retry", "check", "2026-10-19T02:00:00Z", "succeeded")
	pre.State = "succeeded"
	pre.Attempts[0].State = "succeeded"
	h = historySummary(original.ID, []*Job{formal, pre, original})
	if h.Accounts[0].RetryCheck != nil || h.Attention || h.State != "succeeded" {
		t.Fatal("superseded retry warning remained", h)
	}
}

func TestHistoryRejectsRetryFromOldFailedRecordAfterAccountSucceeded(t *testing.T) {
	s, _, req := fixture(t)
	s.engine = &fakeEngine{}
	pre, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, s, pre)
	req.DryRun = false
	req.PreflightID = pre
	base, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, s, base)
	_ = s.mutate(base, func(j *Job) {
		j.Attempts[0].State = "failed"
		j.State = "partial_failed"
		j.Request.Listing = &listing.File{Fields: listing.Fields{Description: "历史文案"}}
	})
	rpre, err := s.Retry(base, []string{"desktopcn"})
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, s, rpre)
	rj, _ := s.GetJob(rpre)
	if rj.Request.Listing != nil {
		t.Fatal("retry retained historical listing")
	}
	original, _ := s.GetJob(base)
	if original.Request.Listing == nil || original.Request.Listing.Description != "历史文案" {
		t.Fatal("retry modified original historical listing")
	}
	rreq := rj.Request
	rreq.DryRun = false
	rreq.PreflightID = rpre
	live, err := s.Start(rreq)
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, s, live)
	if _, err = s.Retry(base, []string{"desktopcn"}); err == nil {
		t.Fatal("old failed record resubmitted successful account")
	}
	page := s.QueryHistory(HistoryQuery{})
	if page.Total != 1 || page.Items[0].State != "succeeded" {
		t.Fatal(page)
	}
}
