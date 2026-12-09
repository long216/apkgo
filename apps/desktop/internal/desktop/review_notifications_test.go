package desktop

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KevinGong2013/apkgo/v4/pkg/store"
)

func configureReviewWebhook(t *testing.T, s *Service, send func(*http.Request) (*http.Response, error)) {
	t.Helper()
	v, _ := s.Settings()
	v.FeishuWebhookURL = testFeishuURL
	if err := s.SaveSettings(v); err != nil {
		t.Fatal(err)
	}
	s.feishuClient = &http.Client{Transport: feishuTransport(send)}
	s.auditInterval = time.Hour
}

func queryReviewNow(t *testing.T, s *Service, id string) ReviewStatus {
	t.Helper()
	j, _ := s.GetJob(id)
	a := j.Attempts[0]
	s.mu.Lock()
	revision := s.auditRevision[id+"/"+a.Store]
	s.mu.Unlock()
	s.runAudit(context.Background(), auditWork{id: id, attempt: a, pkg: j.Request.Packages[a.Region], profileID: j.Request.ProfileID, engine: s.engine.(auditEngine), revision: revision})
	j, _ = s.GetJob(id)
	return *j.Attempts[0].Review
}
func sendReviewNow(t *testing.T, s *Service) {
	t.Helper()
	w := s.nextReviewNotification()
	if w == nil {
		t.Fatal("expected pending notification")
	}
	s.runReviewNotification(context.Background(), *w)
}

func TestReviewNotificationsOnlyOnApprovalOrRejection(t *testing.T) {
	result := store.AuditResult{State: store.AuditReviewing, Detail: "审核中 cn-secret"}
	s, id := auditFixture(t, func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool) {
		return result, true
	})
	var payloads []string
	configureReviewWebhook(t, s, func(r *http.Request) (*http.Response, error) {
		data, _ := io.ReadAll(r.Body)
		payloads = append(payloads, string(data))
		return feishuResponse(200, `{"code":0}`), nil
	})
	r := queryReviewNow(t, s, id)
	if r.State != "reviewing" || !r.Watching || r.Notification != nil || s.nextReviewNotification() != nil {
		t.Fatal("reviewing must remain visible and keep polling without a notice", r)
	}
	result.Detail = "文案变化，不是状态变化"
	queryReviewNow(t, s, id)
	if s.nextReviewNotification() != nil {
		t.Fatal("same state re-enqueued")
	}
	result.Error = "网络错误 cn-secret"
	r = queryReviewNow(t, s, id)
	if s.nextReviewNotification() != nil || r.State != "reviewing" {
		t.Fatal("query error notified or changed state", r)
	}
	result = store.AuditResult{State: store.AuditRejected, Detail: "签名不一致 cn-secret"}
	r = queryReviewNow(t, s, id)
	if r.Watching || r.Notification == nil {
		t.Fatal("terminal result must stop polling but keep delivery", r)
	}
	sendReviewNow(t, s)
	if len(payloads) != 1 || !strings.Contains(payloads[0], "驳回原因：签名不一致") || strings.Contains(payloads[0], "审核中") || strings.Contains(payloads[0], "cn-secret") {
		t.Fatal(payloads)
	}
	assertFeishuCardTitle(t, payloads[0], "desktopcn · 审核驳回")
	queryReviewNow(t, s, id)
	if s.nextReviewNotification() != nil {
		t.Fatal("terminal state duplicated")
	}
	result = store.AuditResult{State: store.AuditWithdrawn}
	r = queryReviewNow(t, s, id)
	if r.State != "withdrawn" || r.Notification != nil || s.nextReviewNotification() != nil {
		t.Fatal("withdrawal must remain visible without a notice", r)
	}
	j, _ := s.GetJob(id)
	if j.State != "succeeded" || j.Attempts[0].State != "succeeded" {
		t.Fatal("notification changed upload outcome", j)
	}
}

func TestReviewNotificationUnknownUnsupportedAndOtherVersion(t *testing.T) {
	result := store.AuditResult{State: store.AuditUnknown}
	supported := true
	s, id := auditFixture(t, func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool) {
		return result, supported
	})
	var payload string
	configureReviewWebhook(t, s, func(r *http.Request) (*http.Response, error) {
		data, _ := io.ReadAll(r.Body)
		payload = string(data)
		return feishuResponse(200, `{"code":0}`), nil
	})
	queryReviewNow(t, s, id)
	if s.nextReviewNotification() != nil {
		t.Fatal("unknown state notified")
	}
	supported = false
	queryReviewNow(t, s, id)
	if s.nextReviewNotification() != nil {
		t.Fatal("unsupported state notified")
	}
	supported = true
	result = store.AuditResult{State: store.AuditReviewing, VersionName: "0.9", VersionCode: 99}
	r := queryReviewNow(t, s, id)
	if r.Scope != "application" || r.ApplicationState != "reviewing" || s.nextReviewNotification() != nil {
		t.Fatal("application-level reviewing must remain visible without a notice", r)
	}
	result.State = store.AuditApproved
	r = queryReviewNow(t, s, id)
	if r.Scope != "application" || r.State != "unknown" {
		t.Fatal("wrong version attributed to submission", r)
	}
	sendReviewNow(t, s)
	for _, text := range []string{"应用状态", "0.9 (99)"} {
		if !strings.Contains(payload, text) {
			t.Fatal("missing attribution", text, payload)
		}
	}
	if strings.Contains(payload, "1.0 (100)") {
		t.Fatal("card displays a different build as the reviewed version", payload)
	}
	assertFeishuCardTitle(t, payload, "desktopcn · 应用状态 · 审核通过")
	result.VersionName, result.VersionCode = "1.0", 100
	r = queryReviewNow(t, s, id)
	if r.Scope != "submission" {
		t.Fatal(r)
	}
	sendReviewNow(t, s)
	if strings.Count(payload, "1.0 (100)") != 1 || strings.Contains(payload, "状态变化") {
		t.Fatal(payload)
	}
	assertFeishuCardTitle(t, payload, "desktopcn · 审核通过")
}

func TestVivoReviewCardShowsVersionAndAvailability(t *testing.T) {
	s, _, req := fixture(t)
	work := reviewNotificationWork{
		job:     Job{Request: req, ProfileName: "vidu"},
		attempt: Attempt{Store: "vivo", Region: "domestic", VersionName: "4.3.7", VersionCode: 208101145},
		notice:  ReviewNotification{Scope: "submission", State: "approved", Detail: "上架状态：已上架", VersionName: "4.3.7", VersionCode: 208101145},
	}
	data, err := json.Marshal(s.reviewCard(work))
	if err != nil {
		t.Fatal(err)
	}
	card := string(data)
	assertFeishuCardTitle(t, card, "vivo · 审核通过")
	for _, value := range []string{"4.3.7 (208101145)", "com.cn", "vidu", "已上架"} {
		if strings.Count(card, value) != 1 {
			t.Fatalf("expected one %q in %s", value, card)
		}
	}
	for _, value := range []string{"状态变化", "商店返回版本", "商店配置", "商店说明", "通知编号"} {
		if strings.Contains(card, value) {
			t.Fatalf("unexpected %q in %s", value, card)
		}
	}
}

func TestTencentReviewCardShowsOnlyCurrentApplicationStatus(t *testing.T) {
	s, p, req := fixture(t)
	for _, tc := range []struct{ state, status, reason string }{
		{"approved", "审核通过", ""},
		{"rejected", "审核驳回", "隐私政策链接无法打开"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			work := reviewNotificationWork{
				job:     Job{Request: req, ProfileName: p.Name},
				attempt: Attempt{Store: "tencent", Region: "domestic", VersionName: "4.3.7", VersionCode: 208101145},
				notice:  ReviewNotification{Scope: "application", State: tc.state, Detail: tc.reason, VersionName: "4.3.6", VersionCode: 208101139},
			}
			data, err := json.Marshal(s.reviewCard(work))
			if err != nil {
				t.Fatal(err)
			}
			card := string(data)
			assertFeishuCardTitle(t, card, "应用宝 · "+tc.status)
			for _, want := range []string{"com.cn", tc.reason} {
				if !strings.Contains(card, want) {
					t.Fatalf("missing %q in %s", want, card)
				}
			}
			for _, unwanted := range []string{"应用状态", "注意：", "本次提交", "审核中", "提交版本", "商店返回版本", "208101145", "208101139"} {
				if strings.Contains(card, unwanted) {
					t.Fatalf("found %q in %s", unwanted, card)
				}
			}
		})
	}
}

func TestTencentReviewNotificationFollowsLatestSuccessfulSubmission(t *testing.T) {
	s, profile, req := fixture(t)
	const account = "tencent.company"
	profile.Channels = append(profile.Channels, Channel{Store: account})
	if _, err := s.SaveProfile(profile); err != nil {
		t.Fatal(err)
	}
	state := store.AuditReviewing
	s.engine = &auditTestEngine{query: func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool) {
		return store.AuditResult{State: state}, true
	}}
	sends := 0
	configureReviewWebhook(t, s, func(*http.Request) (*http.Response, error) {
		sends++
		return feishuResponse(200, `{"code":0}`), nil
	})
	addPublication := func(id, createdAt, result string) {
		t.Helper()
		j := Job{ID: id, Kind: "publish", State: result, CreatedAt: createdAt, Request: req,
			Attempts: []Attempt{{Store: account, Region: "domestic", State: result, Review: &ReviewStatus{State: "pending", Watching: true}}}}
		j.Request.DryRun = false
		if err := s.db.saveJob(j); err != nil {
			t.Fatal(err)
		}
		s.jobs[id] = &j
	}
	addPublication("previous", "2026-12-07T08:00:00Z", "succeeded")
	addPublication("failed", "2026-12-07T09:00:00Z", "failed")
	if review := queryReviewNow(t, s, "previous"); !review.Watching || review.ApplicationState != "reviewing" {
		t.Fatal("application under review must keep polling", review)
	}
	state = store.AuditApproved
	if review := queryReviewNow(t, s, "previous"); review.Watching || review.NextCheckAt != "" ||
		review.State != "unknown" || review.ApplicationState != "approved" {
		t.Fatal("application approval must stop polling without claiming this submission passed", review)
	}
	stale := s.nextReviewNotification()
	if stale == nil || stale.job.ID != "previous" {
		t.Fatal("a later failed submission suppressed the latest success")
	}

	addPublication("current", "2026-12-07T10:00:00Z", "succeeded")
	if s.nextReviewNotification() != nil {
		t.Fatal("obsolete notification is still eligible")
	}
	s.runReviewNotification(context.Background(), *stale)
	if sends != 0 {
		t.Fatal("notification selected before a newer submission was sent")
	}

	state = store.AuditRejected
	if old := queryReviewNow(t, s, "previous"); old.ApplicationState != "rejected" || old.Notification != nil {
		t.Fatal("old job lost its audit result or queued a notification", old)
	}
	if review := queryReviewNow(t, s, "current"); review.Watching || review.NextCheckAt != "" ||
		review.State != "unknown" || review.ApplicationState != "rejected" {
		t.Fatal("application rejection must stop polling without claiming this submission failed", review)
	}
	if pending := s.nextReviewNotification(); pending == nil || pending.job.ID != "current" {
		t.Fatal("latest submission did not queue the application outcome")
	}
	sendReviewNow(t, s)
	queryReviewNow(t, s, "previous")
	queryReviewNow(t, s, "current")
	if sends != 1 || s.nextReviewNotification() != nil {
		t.Fatal("duplicate application notification", sends)
	}
}

func TestReviewNotificationDedupAndPendingSurviveRestart(t *testing.T) {
	result := store.AuditResult{State: store.AuditApproved}
	s, id := auditFixture(t, func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool) {
		return result, true
	})
	sends := 0
	transport := func(*http.Request) (*http.Response, error) { sends++; return feishuResponse(200, `{"code":0}`), nil }
	configureReviewWebhook(t, s, transport)
	queryReviewNow(t, s, id)
	other, err := NewService(s.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	other.engine = s.engine
	other.auditInterval = time.Hour
	other.feishuClient = s.feishuClient
	sendReviewNow(t, other)
	queryReviewNow(t, other, id)
	if other.nextReviewNotification() != nil || sends != 1 {
		t.Fatal("restart duplicated notice", sends)
	}
	result.State = store.AuditRejected
	queryReviewNow(t, other, id)
	sendReviewNow(t, other)
	if sends != 2 {
		t.Fatal(sends)
	}
}

func TestReviewNotificationUpgradeDiscardsQueuedIntermediateStatuses(t *testing.T) {
	for _, state := range []store.AuditState{store.AuditReviewing, store.AuditWithdrawn} {
		t.Run(string(state), func(t *testing.T) {
			s, id := auditFixture(t, func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool) {
				return store.AuditResult{State: state}, true
			})
			configureReviewWebhook(t, s, func(*http.Request) (*http.Response, error) {
				t.Fatal("unexpected send")
				return nil, nil
			})
			queryReviewNow(t, s, id)
			if err := s.mutate(id, func(j *Job) {
				r := j.Attempts[0].Review
				r.Notification = newReviewNotification(r, r.NotificationKey)
				r.NotificationError = "旧通知等待重试"
			}); err != nil {
				t.Fatal(err)
			}
			reloaded, err := NewService(s.dir, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer reloaded.Close()
			if reloaded.nextReviewNotification() != nil {
				t.Fatal("old intermediate notice is still queued")
			}
			var body string
			if err := reloaded.db.db.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&body); err != nil {
				t.Fatal(err)
			}
			var saved Job
			if err := json.Unmarshal([]byte(body), &saved); err != nil {
				t.Fatal(err)
			}
			r := saved.Attempts[0].Review
			if r.State != string(state) || r.Notification != nil || r.NotificationError != "" {
				t.Fatal("upgrade did not persist the cleanup while retaining the review", r)
			}
		})
	}
}

func TestReviewNotificationFailureRetriesAndIsVisible(t *testing.T) {
	s, id := auditFixture(t, func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool) {
		return store.AuditResult{State: store.AuditApproved}, true
	})
	sends := 0
	configureReviewWebhook(t, s, func(*http.Request) (*http.Response, error) {
		sends++
		return feishuResponse(200, `{"code":1,"msg":"test-token"}`), nil
	})
	queryReviewNow(t, s, id)
	for i := 1; i <= 3; i++ {
		sendReviewNow(t, s)
		j, _ := s.GetJob(id)
		r := j.Attempts[0].Review
		if r.Notification.Attempts != i || r.NotificationError == "" || strings.Contains(r.NotificationError, "test-token") || r.State != "approved" {
			t.Fatal(r)
		}
		if i < 3 {
			if s.nextReviewNotification() != nil {
				t.Fatal("retry backoff ignored")
			}
			if err := s.mutate(id, func(j *Job) { j.Attempts[0].Review.Notification.NextAt = now() }); err != nil {
				t.Fatal(err)
			}
		}
	}
	if s.nextReviewNotification() != nil || sends != 3 {
		t.Fatal("retry limit ignored", sends)
	}
	j, _ := s.GetJob(id)
	h := historySummary(id, []*Job{&j})
	if !h.Attention || h.Accounts[0].Attempt.Review.NotificationError == "" || j.State != "succeeded" {
		t.Fatal(h, j)
	}
	// A deliberate manual refresh resets exhausted delivery without resuming
	// a terminal status watch. No background loop is required by this fixture.
	s.auditStop = func() {}
	s.auditRevision = map[string]uint64{}
	s.auditWake = make(chan struct{}, 1)
	if err := s.RefreshAudit(id, "desktopcn"); err != nil {
		t.Fatal(err)
	}
	s.feishuClient = &http.Client{Transport: feishuTransport(func(*http.Request) (*http.Response, error) { sends++; return feishuResponse(200, `{"code":0}`), nil })}
	queryReviewNow(t, s, id)
	sendReviewNow(t, s)
	j, _ = s.GetJob(id)
	if j.Attempts[0].Review.Notification != nil || j.Attempts[0].Review.NotificationError != "" || j.Attempts[0].Review.Watching || sends != 4 {
		t.Fatal(j, sends)
	}
}

func TestReviewNotificationRecoversAfterFailureAndDisabledDoesNotReplay(t *testing.T) {
	result := store.AuditResult{State: store.AuditApproved}
	s, id := auditFixture(t, func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool) {
		return result, true
	})
	first := true
	configureReviewWebhook(t, s, func(*http.Request) (*http.Response, error) {
		if first {
			first = false
			return feishuResponse(500, ""), nil
		}
		return feishuResponse(200, `{"code":0}`), nil
	})
	queryReviewNow(t, s, id)
	sendReviewNow(t, s)
	if err := s.mutate(id, func(j *Job) { j.Attempts[0].Review.Notification.NextAt = now() }); err != nil {
		t.Fatal(err)
	}
	sendReviewNow(t, s)
	j, _ := s.GetJob(id)
	if j.Attempts[0].Review.Notification != nil || j.Attempts[0].Review.NotificationError != "" {
		t.Fatal(j)
	}
	v, _ := s.Settings()
	v.FeishuWebhookURL = ""
	if err := s.SaveSettings(v); err != nil {
		t.Fatal(err)
	}
	result.State = store.AuditRejected
	queryReviewNow(t, s, id)
	if s.nextReviewNotification() != nil {
		t.Fatal("disabled webhook enqueued")
	}
	v.FeishuWebhookURL = testFeishuURL
	if err := s.SaveSettings(v); err != nil {
		t.Fatal(err)
	}
	queryReviewNow(t, s, id)
	if s.nextReviewNotification() != nil {
		t.Fatal("enabling webhook replayed cached state")
	}
}

func TestReviewNotificationLegacyBaselineAndDemo(t *testing.T) {
	s, id := auditFixture(t, func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool) {
		return store.AuditResult{State: store.AuditApproved}, true
	})
	configureReviewWebhook(t, s, func(*http.Request) (*http.Response, error) { t.Fatal("unexpected network"); return nil, nil })
	if err := s.mutate(id, func(j *Job) {
		j.Attempts[0].Review = &ReviewStatus{Scope: "submission", State: "approved", VersionName: "1.0", VersionCode: 100, CheckedAt: now()}
	}); err != nil {
		t.Fatal(err)
	}
	queryReviewNow(t, s, id)
	if s.nextReviewNotification() != nil {
		t.Fatal("old cached state replayed")
	}
	if err := s.mutate(id, func(j *Job) {
		r := j.Attempts[0].Review
		r.Notification = newReviewNotification(r, reviewNotificationKey(r))
	}); err != nil {
		t.Fatal(err)
	}
	s.engine = demoEngine{}
	if s.nextReviewNotification() != nil {
		t.Fatal("demo selected notification")
	}
}

func TestReviewNotificationCancellationAndStorageFailure(t *testing.T) {
	s, id := auditFixture(t, func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool) {
		return store.AuditResult{State: store.AuditApproved}, true
	})
	configureReviewWebhook(t, s, func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, r.Context().Err() })
	queryReviewNow(t, s, id)
	w := s.nextReviewNotification()
	if w == nil {
		t.Fatal("missing notice")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	s.runReviewNotification(ctx, *w)
	j, _ := s.GetJob(id)
	if j.Attempts[0].Review.Notification == nil || j.Attempts[0].Review.State != "approved" {
		t.Fatal(j)
	}
	if err := s.mutate(id, func(j *Job) { j.Attempts[0].Review.Notification.NextAt = now() }); err != nil {
		t.Fatal(err)
	}
	w = s.nextReviewNotification()
	if _, err := s.db.db.Exec(`CREATE TRIGGER fail_notice_write BEFORE UPDATE ON jobs BEGIN SELECT RAISE(FAIL, 'storage failure'); END`); err != nil {
		t.Fatal(err)
	}
	s.feishuClient = &http.Client{Transport: feishuTransport(func(*http.Request) (*http.Response, error) { t.Fatal("untracked message sent"); return nil, nil })}
	s.runReviewNotification(context.Background(), *w)
	if s.nextReviewNotification() != nil {
		t.Fatal("disk failure caused hot loop")
	}
	j, _ = s.GetJob(id)
	data, _ := json.Marshal(j.Attempts[0].Review)
	if !strings.Contains(string(data), "保存失败") {
		t.Fatal(string(data))
	}
}

func TestReviewNotificationMonitorDeliversChangesEndToEnd(t *testing.T) {
	var queries atomic.Int32
	s, id := auditFixture(t, func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool) {
		state := store.AuditReviewing
		if queries.Add(1) >= 3 {
			state = store.AuditApproved
		}
		return store.AuditResult{State: state}, true
	})
	var sends atomic.Int32
	cards := make(chan string, 4)
	configureReviewWebhook(t, s, func(r *http.Request) (*http.Response, error) {
		data, _ := io.ReadAll(r.Body)
		cards <- string(data)
		sends.Add(1)
		return feishuResponse(200, `{"code":0}`), nil
	})
	s.StartAuditMonitor(10 * time.Millisecond)
	select {
	case card := <-cards:
		if !strings.Contains(card, "审核通过") {
			t.Fatal(card)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("monitor did not deliver approval card")
	}
	r := waitReview(t, s, id, func(r ReviewStatus) bool { return r.State == "approved" && r.Notification == nil })
	if r.Watching || sends.Load() != 1 || queries.Load() != 3 {
		t.Fatal(r, sends.Load(), queries.Load())
	}
}

func TestReviewNotificationDisableDropsPendingIncludingExhausted(t *testing.T) {
	s, id := auditFixture(t, func(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool) {
		return store.AuditResult{State: store.AuditApproved}, true
	})
	configureReviewWebhook(t, s, func(*http.Request) (*http.Response, error) { t.Fatal("unexpected send"); return nil, nil })
	queryReviewNow(t, s, id)
	if err := s.mutate(id, func(j *Job) {
		r := j.Attempts[0].Review
		r.Notification.Attempts = 3
		r.NotificationError = "通知失败"
	}); err != nil {
		t.Fatal(err)
	}
	v, _ := s.Settings()
	v.FeishuWebhookURL = ""
	if err := s.SaveSettings(v); err != nil {
		t.Fatal(err)
	}
	j, _ := s.GetJob(id)
	if j.Attempts[0].Review.Notification != nil || j.Attempts[0].Review.NotificationError != "" {
		t.Fatal(j)
	}
	other, err := NewService(s.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	j, _ = other.GetJob(id)
	if j.Attempts[0].Review.Notification != nil {
		t.Fatal("disabled pending notification retained on disk")
	}
}
