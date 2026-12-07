package desktop

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/KevinGong2013/apkgo/v4/pkg/apkgo"
	"github.com/KevinGong2013/apkgo/v4/pkg/config"
	"github.com/KevinGong2013/apkgo/v4/pkg/store"
	"github.com/KevinGong2013/apkgo/v4/pkg/uploader"
)

func init() {
	for _, name := range []string{"desktopworkerblocked", "desktopworkersuccess", "desktopworkeruploadblocked"} {
		store.Register(name, store.ConfigSchema{Name: name, AcceptsAAB: true}, func(map[string]string) (store.Store, error) { return nil, nil })
	}
}

type publishTestStore struct{ name, url string }

func (s *publishTestStore) Name() string { return s.name }
func (s *publishTestStore) Upload(_ context.Context, _ *store.UploadRequest) *store.UploadResult {
	if s.url != "" {
		resp, err := http.Post(s.url, "application/json", strings.NewReader(`{"fake_upload":true}`))
		if err != nil {
			return &store.UploadResult{Store: s.name, Error: err.Error()}
		}
		resp.Body.Close()
	}
	return &store.UploadResult{Store: s.name, Success: true, ExternalID: "local-submission-id"}
}

// Use the exact production dispatch when coreEngine starts the test executable.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == PublishWorkerArgument {
		if RunPublishWorker(os.Stdin, os.Stdout) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestPublishWorkerHelper(t *testing.T) {
	if os.Getenv("APKGO_DESKTOP_PUBLISH_TEST_WORKER") != "1" {
		t.Skip("subprocess helper")
	}
	switch os.Getenv("APKGO_DESKTOP_PUBLISH_TEST_MODE") {
	case "bad-output":
		fmt.Fprintln(os.Stdout, "secret-marker: invalid output")
		os.Exit(0)
	case "failure":
		fmt.Fprintln(os.Stderr, "secret-marker: child failure")
		os.Exit(1)
	}
	store.Register(adapterPrefix+"desktopworkerblocked", store.ConfigSchema{Name: adapterPrefix + "desktopworkerblocked", AcceptsAAB: true}, func(values map[string]string) (store.Store, error) {
		// Deliberately reproduce authentication without a context or timeout.
		resp, err := http.Post(values["url"], "application/json", strings.NewReader(`{"fake_auth":true}`))
		if err != nil {
			return nil, err
		}
		resp.Body.Close()
		return nil, fmt.Errorf("unexpected authentication response")
	})
	for _, name := range []string{"desktopworkersuccess", "desktopworkeruploadblocked"} {
		store.Register(adapterPrefix+name, store.ConfigSchema{Name: adapterPrefix + name, AcceptsAAB: true}, func(values map[string]string) (store.Store, error) {
			return &accountStore{name: values["desktop_original"], Store: &publishTestStore{name: values["desktop_original"], url: values["url"]}}, nil
		})
	}
	if RunPublishWorker(os.Stdin, os.Stdout) != nil {
		os.Exit(1)
	}
	os.Exit(0)
}
func testPublishCommand(t *testing.T, ctx context.Context, mode string) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(ctx, executable, "-test.run=^TestPublishWorkerHelper$")
	command.Env = append(os.Environ(), "APKGO_DESKTOP_PUBLISH_TEST_WORKER=1", "APKGO_DESKTOP_PUBLISH_TEST_MODE="+mode)
	configureAuditProcess(command)
	return command
}
func TestPublishAuthenticationCanCancelAndTimeout(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		t.Run(fmt.Sprint("deadline=", deadline), func(t *testing.T) {
			url, started, disconnected := blockingAuditServer(t)
			ctx, cancel := context.WithCancel(context.Background())
			if deadline {
				cancel()
				ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
			}
			defer cancel()
			path := filepath.Join(t.TempDir(), "test.aab")
			writeAABFixture(t, path, aabTestManifest("com.test", true))
			job := apkgo.Job{APKFile: path, Stores: []string{"desktopworkerblocked"}, DryRun: true, Config: &config.Config{Stores: map[string]map[string]string{"desktopworkerblocked": {"url": url, "package_name": "com.test"}}}}
			command := testPublishCommand(t, ctx, "")
			done := make(chan error, 1)
			go func() { _, err := runPublishProcess(ctx, command, job); done <- err }()
			select {
			case <-started:
			case <-time.After(4 * time.Second):
				t.Fatal("authentication never started")
			}
			want := context.Canceled
			if deadline {
				want = context.DeadlineExceeded
			} else {
				cancel()
			}
			select {
			case err := <-done:
				if !errors.Is(err, want) || command.ProcessState == nil {
					t.Fatal("worker not terminated", err)
				}
			case <-time.After(6 * time.Second):
				t.Fatal("stalled authentication blocked cancellation")
			}
			select {
			case <-disconnected:
			case <-time.After(3 * time.Second):
				t.Fatal("authentication connection leaked")
			}
		})
	}
}
func TestPublishProtocolProgressHooksAndOutputSafety(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix shell fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	path, err := filepath.Abs("../../../../pkg/store/xiaomi/testdata/helloworld.apk")
	if err != nil {
		t.Fatal(err)
	}
	s, _, _ := fixture(t)
	s.jobs["stream"] = &Job{ID: "stream", Attempts: []Attempt{{Store: "script.first", State: "running"}}}
	pm := &guiProgress{service: s, id: "stream", channels: []Channel{}, reporters: map[string]*guiReporter{}}
	var submitted, hook bool
	job := apkgo.Job{APKFile: path, Stores: []string{"script.first"}, Config: &config.Config{Stores: map[string]map[string]string{"script.first": {"command": "exit 0", "after": "exit 1", "secret": "secret-marker"}}}, Progress: pm, Events: func(e uploader.Event) {
		if e.Type == uploader.EventStoreEnd && e.Result != nil && e.Result.Success {
			submitted = true
		}
		if e.Type == uploader.EventHookRun && e.Hook == "after" && e.Err != nil {
			hook = true
		}
	}}
	command := testPublishCommand(t, ctx, "")
	result, err := runPublishProcess(ctx, command, job)
	if err != nil || result == nil || !result.Results[0].Success || !submitted || !hook {
		t.Fatal("lost streamed result or hook", result, err, submitted, hook)
	}
	j, _ := s.GetJob("stream")
	if j.Attempts[0].State != "succeeded" || j.Attempts[0].Phase != "running" {
		t.Fatal("lost progress", j)
	}
	if strings.Contains(strings.Join(command.Args, " ")+strings.Join(command.Env, " "), "secret-marker") {
		t.Fatal("credentials in argv/env")
	}
	for _, mode := range []string{"bad-output", "failure"} {
		_, err := runPublishProcess(ctx, testPublishCommand(t, ctx, mode), job)
		if err == nil || strings.Contains(err.Error(), "secret-marker") {
			t.Fatal("unsafe error", mode, err)
		}
	}
}

type publishCommandEngine struct{ t *testing.T }

func (e publishCommandEngine) Run(ctx context.Context, j apkgo.Job) (*apkgo.Result, error) {
	return runPublishProcess(ctx, testPublishCommand(e.t, ctx, ""), j)
}
func (publishCommandEngine) Diagnose(context.Context, apkgo.DiagnoseJob) (*apkgo.DiagnoseResult, error) {
	return nil, nil
}

func TestPublishCancelWaitsForExitPreservesSubmissionAndCleansCredentials(t *testing.T) {
	url, started, _ := blockingAuditServer(t)
	s, p, req := fixture(t)
	s.engine = publishCommandEngine{t}
	p.Channels = []Channel{{Store: "desktopworkersuccess"}, {Store: "desktopworkeruploadblocked", Credentials: map[string]string{"url": url}}}
	if _, err := s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	req.Stores = []string{"desktopworkersuccess", "desktopworkeruploadblocked"}
	req.Bindings = map[string]string{"desktopworkersuccess": "domestic", "desktopworkeruploadblocked": "domestic"}
	id, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	pre := waitJob(t, s, id)
	if pre.State != "succeeded" {
		t.Fatal(pre)
	}
	req = pre.Request
	req.DryRun = false
	req.PreflightID = id
	id, err = s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("upload never started")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		j, _ := s.GetJob(id)
		if j.Attempts[0].ExternalID == "local-submission-id" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("submission not streamed before remaining stores exit", j)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := s.Cancel(id); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { s.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("cancel and exit would remain blocked")
	}
	j, _ := s.GetJob(id)
	if j.State != "cancelled" || j.Cancelling || s.Active() || j.Attempts[0].State != "succeeded" || j.Attempts[0].ExternalID != "local-submission-id" || j.Attempts[1].State != "cancelled" {
		t.Fatal("lost success or premature cancellation", j)
	}
	files, err := os.ReadDir(filepath.Join(s.dir, "credentials-temp"))
	if err != nil || len(files) != 0 {
		t.Fatal("temporary credentials not cleaned", files, err)
	}
}
