package desktop

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/KevinGong2013/apkgo/v4/pkg/store"
)

// A child of the test binary runs the production worker protocol and the
// real registry dispatch, with a local-only auditor whose authentication
// request intentionally does not use context (like legacy store constructors).
func TestAuditWorkerHelper(t *testing.T) {
	if os.Getenv("APKGO_DESKTOP_AUDIT_TEST_WORKER") != "1" {
		t.Skip("subprocess helper")
	}
	switch os.Getenv("APKGO_DESKTOP_AUDIT_TEST_MODE") {
	case "bad-output":
		fmt.Fprint(os.Stdout, "secret-marker: invalid output")
		os.Exit(0)
	case "failure":
		fmt.Fprintln(os.Stderr, "secret-marker: child panic")
		os.Exit(1)
	}
	store.RegisterAuditor("desktop-worker-success", func(_ context.Context, _ map[string]string, q store.AuditQuery) store.AuditResult {
		return store.AuditResult{State: store.AuditApproved, VersionCode: q.VersionCode, VersionName: q.VersionName, Detail: "local test"}
	})
	store.RegisterAuditor("desktop-worker-blocked", func(_ context.Context, _ map[string]string, _ store.AuditQuery) store.AuditResult {
		response, err := http.Post(os.Getenv("APKGO_DESKTOP_AUDIT_TEST_URL"), "application/json", strings.NewReader(`{"fake_auth":true}`))
		if err != nil {
			return store.AuditResult{Error: err.Error()}
		}
		response.Body.Close()
		return store.AuditResult{State: store.AuditApproved}
	})
	if err := RunAuditWorker(os.Stdin, os.Stdout); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func testAuditCommand(t *testing.T, ctx context.Context, url, mode string) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(ctx, executable, "-test.run=^TestAuditWorkerHelper$")
	command.Env = append(os.Environ(), "APKGO_DESKTOP_AUDIT_TEST_WORKER=1", "APKGO_DESKTOP_AUDIT_TEST_URL="+url, "APKGO_DESKTOP_AUDIT_TEST_MODE="+mode)
	configureAuditProcess(command)
	return command
}

func blockingAuditServer(t *testing.T) (string, <-chan struct{}, <-chan struct{}) {
	t.Helper()
	started, disconnected := make(chan struct{}, 1), make(chan struct{}, 1)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		r.Body.Close()
		started <- struct{}{}
		select {
		case <-r.Context().Done():
			disconnected <- struct{}{}
		case <-release:
		}
	}))
	t.Cleanup(func() { close(release); server.Close() })
	return server.URL, started, disconnected
}

func TestAuditProcessCancelsAuthenticationWithoutContext(t *testing.T) {
	url, started, disconnected := blockingAuditServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	command := testAuditCommand(t, ctx, url, "")
	done := make(chan store.AuditResult, 1)
	go func() {
		r, _ := runAuditProcess(ctx, command, auditWorkerRequest{Store: "desktop-worker-blocked"})
		done <- r
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("authentication request did not start")
	}
	cancel()
	select {
	case r := <-done:
		if !strings.Contains(r.Error, "context canceled") || command.ProcessState == nil {
			t.Fatal("query process did not stop", r)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("non-context authentication prevented cancellation")
	}
	select {
	case <-disconnected:
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled child left authentication connection open")
	}
}

func TestAuditProcessDeadlineKillsStalledAuthentication(t *testing.T) {
	url, started, _ := blockingAuditServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	command := testAuditCommand(t, ctx, url, "")
	done := make(chan store.AuditResult, 1)
	go func() {
		r, _ := runAuditProcess(ctx, command, auditWorkerRequest{Store: "desktop-worker-blocked"})
		done <- r
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("authentication request did not start")
	}
	select {
	case r := <-done:
		if !strings.Contains(r.Error, "deadline exceeded") || command.ProcessState == nil {
			t.Fatal("timeout did not terminate child", r)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("authentication exceeded query deadline")
	}
}

func TestAuditWorkerProtocolAndOutputSafety(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	request := auditWorkerRequest{Store: "desktop-worker-success", Config: map[string]string{"client_secret": "secret-marker"}, Query: store.AuditQuery{Package: "com.test", VersionCode: 42, VersionName: "1.2.3", ExternalID: "release-123"}}
	command := testAuditCommand(t, ctx, "", "")
	r, supported := runAuditProcess(ctx, command, request)
	if !supported || r.Error != "" || r.State != store.AuditApproved || r.VersionCode != 42 {
		t.Fatal("worker protocol failed", r, supported)
	}
	if strings.Contains(strings.Join(command.Args, " ")+strings.Join(command.Env, " "), "secret-marker") {
		t.Fatal("credentials leaked to command arguments or environment")
	}
	request.Store = "pgyer"
	r, supported = runAuditProcess(ctx, testAuditCommand(t, ctx, "", ""), request)
	if supported || r.Error != "" {
		t.Fatal("unsupported store was misreported", r, supported)
	}
	for _, mode := range []string{"bad-output", "failure"} {
		r, supported = runAuditProcess(ctx, testAuditCommand(t, ctx, "", mode), request)
		if !supported || r.Error == "" || strings.Contains(r.Error, "secret-marker") {
			t.Fatal("unsafe child output reached history", mode, r)
		}
	}
}
