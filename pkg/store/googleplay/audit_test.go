package googleplay

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-resty/resty/v2"

	"github.com/KevinGong2013/apkgo/v4/pkg/store"
)

func auditServer(t *testing.T, status int, body string) *Store {
	t.Helper()
	const basePath = "/androidpublisher/v3/applications/com.example.app"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != basePath+"/tracks/beta/releases" {
			t.Errorf("unexpected audit request: %s %s", r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return &Store{
		client:      resty.New().SetBaseURL(server.URL + basePath),
		packageName: "com.example.app",
		track:       "beta",
	}
}

func TestAuditVersionMatchesArtifactAndTrack(t *testing.T) {
	const body = `{"releases":[
		{"track":"beta","releaseLifecycleState":"RELEASE_LIFECYCLE_STATE_PUBLISHED","activeArtifacts":[{"versionCode":90}]},
		{"track":"production","releaseLifecycleState":"RELEASE_LIFECYCLE_STATE_NOT_APPROVED","activeArtifacts":[{"versionCode":100}]},
		{"track":"beta","releaseName":"April rollout","releaseLifecycleState":"RELEASE_LIFECYCLE_STATE_IN_REVIEW","activeArtifacts":[{"versionCode":99},{"versionCode":100}]}
	]}`
	s := auditServer(t, http.StatusOK, body)
	got := s.auditVersion(context.Background(), 100)
	if got.Error != "" || got.State != store.AuditReviewing || got.VersionCode != 100 || got.VersionName != "" {
		t.Fatalf("matched version 100: %+v", got)
	}
	got = s.auditVersion(context.Background(), 101)
	if got.Error != "" || got.State != store.AuditUnknown || got.State.Resolved() {
		t.Fatalf("missing version 101: %+v", got)
	}
}

func TestAuditVersionConflictingResults(t *testing.T) {
	const body = `{"releases":[
		{"track":"beta","releaseLifecycleState":"RELEASE_LIFECYCLE_STATE_IN_REVIEW","activeArtifacts":[{"versionCode":42}]},
		{"track":"beta","releaseLifecycleState":"RELEASE_LIFECYCLE_STATE_PUBLISHED","activeArtifacts":[{"versionCode":42}]}
	]}`
	got := auditServer(t, http.StatusOK, body).auditVersion(context.Background(), 42)
	if got.Error != "" || got.State != store.AuditUnknown {
		t.Fatalf("ambiguous version 42: %+v", got)
	}
}

func TestAuditVersionLifecycleStates(t *testing.T) {
	tests := []struct {
		lifecycle string
		state     store.AuditState
	}{
		{"DRAFT", store.AuditUnknown},
		{"NOT_SENT_FOR_REVIEW", store.AuditUnknown},
		{"IN_REVIEW", store.AuditReviewing},
		{"NOT_APPROVED", store.AuditRejected},
		{"APPROVED_NOT_PUBLISHED", store.AuditApproved},
		{"PUBLISHED", store.AuditApproved},
		{"UNSPECIFIED", store.AuditUnknown},
		{"FUTURE_ENUM_VALUE", store.AuditUnknown},
	}
	approved := make(map[string]store.AuditResult)
	for _, tc := range tests {
		t.Run(tc.lifecycle, func(t *testing.T) {
			body := fmt.Sprintf(`{"releases":[{"track":"beta","releaseLifecycleState":"RELEASE_LIFECYCLE_STATE_%s","activeArtifacts":[{"versionCode":42}]}]}`, tc.lifecycle)
			got := auditServer(t, http.StatusOK, body).auditVersion(context.Background(), 42)
			if got.Error != "" || got.State != tc.state || got.VersionCode != 42 {
				t.Errorf("got %+v, want state %s for version 42", got, tc.state)
			}
			if tc.state == store.AuditApproved {
				approved[tc.lifecycle] = got
			}
		})
	}
	if approved["PUBLISHED"] == approved["APPROVED_NOT_PUBLISHED"] {
		t.Error("published and approved pending publication returned identical results")
	}
}

func TestAuditVersionQueryErrors(t *testing.T) {
	s := auditServer(t, http.StatusForbidden, `{"error":{"code":403,"message":"Permission denied."}}`)
	if got := s.auditVersion(context.Background(), 42); !strings.Contains(got.Error, "403") || got.State.Resolved() {
		t.Fatalf("forbidden: %+v", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := s.auditVersion(ctx, 42); !strings.Contains(got.Error, "canceled") || got.State.Resolved() {
		t.Fatalf("canceled: %+v", got)
	}
}

func TestRegisteredAuditRejectsInvalidTargetBeforeAuth(t *testing.T) {
	cfg := map[string]string{"package_name": "com.example.app"}
	for _, tc := range []struct {
		query store.AuditQuery
		want  string
	}{
		{store.AuditQuery{Package: "com.example.app"}, "version"},
		{store.AuditQuery{Package: "com.example.other", VersionCode: 42}, "package"},
	} {
		got, ok := store.QueryAudit(context.Background(), "googleplay", cfg, tc.query)
		if !ok || !strings.Contains(got.Error, tc.want) {
			t.Fatalf("query %+v: supported=%t, result=%+v", tc.query, ok, got)
		}
	}
}
