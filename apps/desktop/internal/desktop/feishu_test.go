package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testFeishuURL = "https://open.feishu.cn/open-apis/bot/v2/hook/test-token"

type feishuTransport func(*http.Request) (*http.Response, error)

func (f feishuTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func feishuResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestFeishuSettingsValidationAndPersistence(t *testing.T) {
	s, p, _ := fixture(t)
	v, _ := s.Settings()
	v.FeishuWebhookURL = "  " + testFeishuURL + "  "
	if err := s.SaveSettings(v); err != nil {
		t.Fatal(err)
	}
	loaded, _ := s.Settings()
	if loaded.FeishuWebhookURL != testFeishuURL {
		t.Fatal(loaded)
	}
	for _, raw := range []string{"http://open.feishu.cn/open-apis/bot/v2/hook/x", "https://evil.invalid/open-apis/bot/v2/hook/x", testFeishuURL + "?token=x", testFeishuURL + "#x", "https://user@open.feishu.cn/open-apis/bot/v2/hook/x", "https://open.feishu.cn:443/open-apis/bot/v2/hook/x", "https://open.feishu.cn/open-apis/bot/v2/hook/"} {
		v.FeishuWebhookURL = raw
		if err := s.SaveSettings(v); err == nil || strings.Contains(err.Error(), "evil.invalid") {
			t.Fatal("invalid or leaking validation", raw, err)
		}
		loaded, _ = s.Settings()
		if loaded.FeishuWebhookURL != testFeishuURL {
			t.Fatal("invalid save overwrote settings")
		}
	}
	backup := filepath.Join(t.TempDir(), "config.json")
	if err := s.ExportProfiles(backup, []string{p.ID}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(backup)
	if strings.Contains(string(data), "test-token") || strings.Contains(string(data), "feishu_webhook") {
		t.Fatal("notification configuration leaked into export")
	}
	other, err := NewService(s.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	loaded, _ = other.Settings()
	if loaded.FeishuWebhookURL != testFeishuURL {
		t.Fatal("webhook was not persisted")
	}
	v.FeishuWebhookURL = ""
	if err := s.SaveSettings(v); err != nil {
		t.Fatal(err)
	}
	loaded, _ = s.Settings()
	if loaded.FeishuWebhookURL != "" {
		t.Fatal("could not disable notifications")
	}
}

func assertFeishuCardTitle(t *testing.T, payload, want string) {
	t.Helper()
	var message struct {
		Card struct {
			Header struct {
				Title struct {
					Content string
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(payload), &message); err != nil {
		t.Fatal(err)
	}
	if title := message.Card.Header.Title.Content; title != want {
		t.Fatalf("title: got %q, want %q", title, want)
	}
	if strings.Contains(payload, "shengshu") || strings.Contains(payload, "APKGo Desktop") || !strings.Contains(payload, "审核") {
		t.Fatal("card exposes the desktop name or lacks the shared keyword")
	}
}

func TestFeishuResponsesAndNoRedirect(t *testing.T) {
	s, _, _ := fixture(t)
	for _, tc := range []struct {
		name, body string
		status     int
		ok         bool
	}{
		{"modern", `{"code":0}`, 200, true},
		{"legacy", `{"StatusCode":0}`, 200, true},
		{"rejected", `{"code":19024,"msg":"test-token"}`, 200, false},
		{"legacy rejected", `{"StatusCode":1}`, 200, false},
		{"contradictory", `{"code":0,"StatusCode":1}`, 200, false},
		{"empty", `{}`, 200, false},
		{"invalid", "test-token", 200, false},
		{"http failure", "test-token", 500, false},
		{"large", strings.Repeat("x", 65537), 200, false},
		{"redirect", "", 302, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			s.feishuClient = &http.Client{Transport: feishuTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
					t.Fatal(r)
				}
				data, err := io.ReadAll(r.Body)
				if err != nil {
					t.Fatal(err)
				}
				assertFeishuCardTitle(t, string(data), "通知测试")
				res := feishuResponse(tc.status, tc.body)
				res.Header.Set("Location", "https://evil.invalid")
				return res, nil
			})}
			err := s.TestFeishuWebhook(context.Background(), testFeishuURL)
			if (err == nil) != tc.ok || calls != 1 {
				t.Fatal(err, calls)
			}
			if err != nil && strings.Contains(err.Error(), "test-token") {
				t.Fatal("token exposed", err)
			}
		})
	}
	s.feishuClient = &http.Client{Transport: feishuTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New(testFeishuURL) })}
	if err := s.TestFeishuWebhook(context.Background(), testFeishuURL); err == nil || strings.Contains(err.Error(), "test-token") {
		t.Fatal(err)
	}
}

func TestFeishuPublicationOnceWithPartialResults(t *testing.T) {
	s, _, req := fixture(t)
	s.engine = &fakeEngine{}
	v, _ := s.Settings()
	v.FeishuWebhookURL = testFeishuURL
	if err := s.SaveSettings(v); err != nil {
		t.Fatal(err)
	}
	var sent atomic.Int32
	var payload string
	s.feishuClient = &http.Client{Transport: feishuTransport(func(r *http.Request) (*http.Response, error) {
		data, _ := io.ReadAll(r.Body)
		payload = string(data)
		sent.Add(1)
		return feishuResponse(200, `{"code":0}`), nil
	})}
	id, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	pre := waitJob(t, s, id)
	if sent.Load() != 0 {
		t.Fatal("preflight sent notification")
	}
	s.engine = &fakeEngine{failCN: true, secret: "cn-secret"}
	live := pre.Request
	live.DryRun = false
	live.PreflightID = id
	id, err = s.Start(live)
	if err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, s, id)
	if j.State != "partial_failed" || sent.Load() != 1 {
		t.Fatal(j, sent.Load())
	}
	assertFeishuCardTitle(t, payload, "提交审核或分发 · 1 / 2 成功")
	for _, expected := range []string{"interactive", "plain_text", "提交成功", "提交失败", "com.cn", "com.global"} {
		if !strings.Contains(payload, expected) {
			t.Fatal("missing card content", expected, payload)
		}
	}
	if strings.Contains(payload, "提交完成不代表审核通过") {
		t.Fatal("unexpected publication footer")
	}
	for _, secret := range []string{"cn-secret", "global-secret", "credentials", s.dir, testFeishuURL} {
		if strings.Contains(payload, secret) {
			t.Fatal("private data in card", secret)
		}
	}
	if j.NotificationError != "" {
		t.Fatal(j)
	}
	// Demonstration publications never send automatically.
	s.engine = demoEngine{}
	s.notifyPublication(context.Background(), id)
	if sent.Load() != 1 {
		t.Fatal("demo sent notification")
	}
}

func TestFeishuFailureIsHistoryWarningNotUploadFailure(t *testing.T) {
	s, _, req := fixture(t)
	s.engine = &fakeEngine{}
	v, _ := s.Settings()
	v.FeishuWebhookURL = testFeishuURL
	if err := s.SaveSettings(v); err != nil {
		t.Fatal(err)
	}
	s.feishuClient = &http.Client{Transport: feishuTransport(func(*http.Request) (*http.Response, error) {
		return feishuResponse(200, `{"code":1,"msg":"test-token"}`), nil
	})}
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
	waitJob(t, s, id)
	j, err := s.GetJob(id)
	if err != nil {
		t.Fatal(err)
	}
	if j.State != "succeeded" || j.NotificationError == "" {
		t.Fatal(j)
	}
	for _, a := range j.Attempts {
		if a.State != "succeeded" {
			t.Fatal(a)
		}
	}
	h := historySummary(pre.ID, []*Job{&j, &pre})
	if !h.Attention || !strings.Contains(h.Warning, "飞书") || strings.Contains(h.Warning, "test-token") {
		t.Fatal(h)
	}
	rows, _ := s.db.jobs()
	for _, row := range rows {
		if row.ID == id && row.NotificationError == "" {
			t.Fatal("warning not persisted")
		}
	}
}

func TestFeishuNotificationCancellationKeepsFinalResults(t *testing.T) {
	s, _, req := fixture(t)
	s.engine = &fakeEngine{}
	v, _ := s.Settings()
	v.FeishuWebhookURL = testFeishuURL
	if err := s.SaveSettings(v); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	s.feishuClient = &http.Client{Transport: feishuTransport(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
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
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("notification not started")
	}
	if err := s.Cancel(id); err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, s, id)
	if j.State != "succeeded" || j.Cancelling {
		t.Fatal("notification cancellation changed submission", j)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.notifyPublication(ctx, id) // A cancelled task must not start another request.
}

func TestFeishuCardVersionAndRedaction(t *testing.T) {
	s, p, req := fixture(t)
	j := Job{ProfileName: "应用", Request: req, Attempts: []Attempt{{Store: p.Channels[0].Store, Region: "domestic", State: "failed", VersionName: "2.3", VersionCode: 23, Error: "rejected cn-secret " + req.Packages["domestic"].Path}}}
	data, _ := json.Marshal(s.publicationCard(j))
	if !strings.Contains(string(data), "2.3 (23)") || strings.Contains(string(data), "cn-secret") || strings.Contains(string(data), s.dir) {
		t.Fatal(string(data))
	}
	j.Attempts = nil
	for range 100 {
		j.Attempts = append(j.Attempts, Attempt{Store: "huawei", Account: strings.Repeat("长", 500), Error: strings.Repeat("错", 500)})
	}
	data, _ = json.Marshal(s.publicationCard(j))
	if len(data) > 20*1024 || !strings.Contains(string(data), "更多账号结果") {
		t.Fatal("oversized card", len(data))
	}
}

func TestFeishuPublicationGroupsMarketsByPackage(t *testing.T) {
	s, _, req := fixture(t)
	j := Job{ProfileName: "vidu", Request: req, Attempts: []Attempt{
		{Store: "huawei", Region: "domestic", State: "succeeded", VersionName: "4.3.7", VersionCode: 145},
		{Store: "oppo", Region: "domestic", State: "failed", VersionName: "4.3.7", VersionCode: 145, Error: "截图格式错误"},
		{Store: "meizu", Region: "domestic", State: "succeeded", Category: "already_done", VersionName: "4.3.7", VersionCode: 145},
		{Store: "googleplay", Region: "overseas", State: "succeeded", VersionName: "4.3.7", VersionCode: 146},
	}}
	data, err := json.Marshal(s.publicationCard(j))
	if err != nil {
		t.Fatal(err)
	}
	body := string(data)
	assertFeishuCardTitle(t, body, "提交结果 · 3 / 4 成功")
	for _, text := range []string{"vidu", "com.cn", "com.global", "国内包 · 4.3.7 (145)", "海外包 · 4.3.7 (146)", "截图格式错误", "该版本已提交"} {
		if strings.Count(body, text) != 1 {
			t.Fatalf("expected one occurrence of %q: %s", text, body)
		}
	}
	if strings.Count(body, "已提交审核") != 2 {
		t.Fatal("previous submission counted as a new submission", body)
	}
	if !strings.Contains(body, `"template":"orange"`) || !strings.Contains(body, `"tag":"column_set"`) ||
		strings.Contains(body, "商店配置") || strings.Contains(body, `"tag":"action"`) {
		t.Fatal(body)
	}
}

func TestFeishuRequestDeadlineAndDisabledNotifications(t *testing.T) {
	s, _, req := fixture(t)
	s.feishuClient = &http.Client{Transport: feishuTransport(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	started := time.Now()
	if err := s.TestFeishuWebhook(ctx, testFeishuURL); err == nil {
		t.Fatal("deadline ignored")
	}
	if time.Since(started) > time.Second {
		t.Fatal("notification blocked past deadline")
	}
	s.engine = &fakeEngine{}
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
	if j := waitJob(t, s, id); j.NotificationError != "" {
		t.Fatal("disabled notification sent request", j)
	}
}
