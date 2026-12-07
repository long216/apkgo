package desktop

import (
	"context"
	"testing"
	"time"

	"github.com/KevinGong2013/apkgo/v4/pkg/store"
)

const playAuditTestAccount = "googleplay.overseas"

func googlePlayAuditFixture(t *testing.T, track string) (*Service, Profile, PublishRequest) {
	t.Helper()
	s, p, req := fixture(t)
	p.Channels = []Channel{{Store: playAuditTestAccount, Credentials: map[string]string{"track": track}}}
	if _, err := s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	req.Stores = []string{playAuditTestAccount}
	req.Bindings = map[string]string{playAuditTestAccount: "overseas"}
	return s, p, req
}

func TestGooglePlayAuditUsesSubmittedTrackAfterProfileChange(t *testing.T) {
	for _, tc := range []struct{ name, configured, want string }{
		{"default", "", "production"},
		{"custom", "closed-testing", "closed-testing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p, req := googlePlayAuditFixture(t, tc.configured)
			s.engine = &auditTestEngine{query: func(_ context.Context, name string, cfg map[string]string, q store.AuditQuery) (store.AuditResult, bool) {
				if name != "googleplay" || cfg["track"] != tc.want || q.Package != "com.global" || q.VersionCode != 42 {
					t.Errorf("audit queried %q track=%q package=%q version=%d", name, cfg["track"], q.Package, q.VersionCode)
				}
				return store.AuditResult{State: store.AuditApproved, VersionCode: q.VersionCode}, true
			}}
			pre, err := s.Start(req)
			if err != nil {
				t.Fatal(err)
			}
			if j := waitJob(t, s, pre); j.State != "succeeded" {
				t.Fatal(j)
			}
			req.PreflightID, req.DryRun = pre, false
			id, err := s.Start(req)
			if err != nil {
				t.Fatal(err)
			}
			j := waitJob(t, s, id)
			if a := j.Attempts[0]; j.State != "succeeded" || a.Track != tc.want || a.VersionCode != 42 {
				t.Fatalf("snapshot at submission: %+v", a)
			}
			p.Channels[0].Credentials["track"] = "internal"
			if _, err := s.SaveProfile(p); err != nil {
				t.Fatal(err)
			}
			s.StartAuditMonitor(time.Hour)
			if err := s.RefreshAudit(id, playAuditTestAccount); err != nil {
				t.Fatal(err)
			}
			r := waitReview(t, s, id, func(r ReviewStatus) bool { return r.State == "approved" })
			if r.Scope != "submission" || r.Watching {
				t.Fatalf("approved review: %+v", r)
			}
		})
	}
}

func TestLegacyGooglePlayRefreshPersistsConfirmedTarget(t *testing.T) {
	s, _, req := googlePlayAuditFixture(t, "internal")
	s.engine = &auditTestEngine{query: func(_ context.Context, _ string, cfg map[string]string, q store.AuditQuery) (store.AuditResult, bool) {
		if cfg["track"] != "closed-beta" || q.VersionCode != 97 {
			t.Errorf("queried track=%q version=%d", cfg["track"], q.VersionCode)
		}
		return store.AuditResult{State: store.AuditReviewing, VersionCode: q.VersionCode}, true
	}}
	req.DryRun = false
	j := Job{ID: "old-play", Kind: "publish", State: "succeeded", CreatedAt: now(), Request: req,
		Attempts: []Attempt{{Store: playAuditTestAccount, State: "succeeded", Region: "overseas", Review: &ReviewStatus{State: "unsupported"}}}}
	if err := s.db.saveJob(j); err != nil {
		t.Fatal(err)
	}
	s.jobs[j.ID] = &j
	id := j.ID
	s.StartAuditMonitor(time.Hour)
	if err := s.RefreshAudit(id, playAuditTestAccount); err == nil {
		t.Fatal("ordinary refresh accepted a historical submission without a target")
	}
	if err := s.RefreshGooglePlayAudit(id, playAuditTestAccount, "", 97); err == nil {
		t.Fatal("used the current profile's track for a historical submission")
	}
	if err := s.RefreshGooglePlayAudit(id, playAuditTestAccount, "closed-beta", 0); err == nil {
		t.Fatal("accepted an absent submitted version")
	}
	if err := s.RefreshGooglePlayAudit(id, playAuditTestAccount, "closed-beta", 97); err != nil {
		t.Fatal(err)
	}
	r := waitReview(t, s, id, func(r ReviewStatus) bool { return r.State == "reviewing" })
	if r.Watching || r.Scope != "submission" {
		t.Fatalf("manual query changed listening preference or lost attribution: %+v", r)
	}
	if err := s.RefreshGooglePlayAudit(id, playAuditTestAccount, "production", 97); err == nil {
		t.Fatal("replaced a previously confirmed track")
	}
	if err := s.RefreshGooglePlayAudit(id, playAuditTestAccount, "closed-beta", 98); err == nil {
		t.Fatal("replaced a previously confirmed version")
	}
	jobs, err := s.db.jobs()
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].Attempts[0].Track != "closed-beta" || jobs[0].Attempts[0].VersionCode != 97 {
		t.Fatalf("persisted audit target: %+v", jobs)
	}
}

func TestLegacyGooglePlayWatchWithMissingTrackStopsBeforeQuery(t *testing.T) {
	s, _, req := googlePlayAuditFixture(t, "production")
	s.engine = &auditTestEngine{query: func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool) {
		t.Error("queried Google Play with an unconfirmed submission track")
		return store.AuditResult{}, true
	}}
	req.DryRun = false
	const id = "legacy-watch"
	s.jobs[id] = &Job{ID: id, Kind: "publish", State: "succeeded", CreatedAt: now(), Request: req,
		Attempts: []Attempt{{Store: playAuditTestAccount, State: "succeeded", Region: "overseas", VersionCode: 42,
			Review: &ReviewStatus{State: "pending", Watching: true, Pending: true, NextCheckAt: now()}}}}
	s.StartAuditMonitor(time.Millisecond)
	r := waitReview(t, s, id, func(r ReviewStatus) bool { return !r.Watching && !r.Pending && !r.Checking })
	if r.NextCheckAt != "" || r.Error == "" {
		t.Fatalf("legacy task remains scheduled or has no guidance: %+v", r)
	}
}
