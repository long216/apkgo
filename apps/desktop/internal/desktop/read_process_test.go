package desktop

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/KevinGong2013/apkgo/v4/pkg/apkgo"
	"github.com/KevinGong2013/apkgo/v4/pkg/config"
	"github.com/KevinGong2013/apkgo/v4/pkg/listing"
	"github.com/KevinGong2013/apkgo/v4/pkg/store"
)

func TestReadWorkerHelper(t *testing.T) {
	if os.Getenv("APKGO_READ_TEST_WORKER") != "1" {
		t.Skip("subprocess helper")
	}
	store.RegisterListingFetcher("script", func(_ context.Context, cfg map[string]string, q store.ListingQuery) store.RemoteListing {
		if os.Getenv("APKGO_READ_TEST_URL") != "" {
			resp, err := http.Post(os.Getenv("APKGO_READ_TEST_URL"), "text/plain", strings.NewReader("fake-auth"))
			if err == nil {
				resp.Body.Close()
			}
		}
		return store.RemoteListing{Brief: "readback", Description: "application " + q.Package}
	})
	store.RegisterDiagnoser("script", func(_ context.Context, _ map[string]string, hint store.DiagnoseHint) []store.Probe {
		return []store.Probe{{Name: "package", Status: "ok", Detail: hint.Package}}
	})
	if RunReadWorker(os.Stdin, os.Stdout) != nil {
		fmt.Fprintln(os.Stderr, "secret-error")
		os.Exit(1)
	}
	os.Exit(0)
}
func readTestCommand(t *testing.T, ctx context.Context, url string) *exec.Cmd {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, bin, "-test.run=^TestReadWorkerHelper$")
	cmd.Env = append(os.Environ(), "APKGO_READ_TEST_WORKER=1", "APKGO_READ_TEST_URL="+url)
	configureAuditProcess(cmd)
	return cmd
}
func TestReadWorkerReturnsListingFilesAndDeeperDiagnosis(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cfg := &config.Config{Stores: map[string]map[string]string{"script.account": {"token": "secret"}}}
	response, err := readProcess(ctx, readTestCommand(t, ctx, ""), readRequest{Listing: &apkgo.ListingJob{Config: cfg, Package: "com.read", OutDir: t.TempDir()}})
	if err != nil || response.Listing == nil || response.Listing.Stores[0].Store != "script.account" {
		t.Fatal(response, err)
	}
	ls, err := listing.Load(response.Listing.File)
	if err != nil || ls.Resolve("script.account").Brief != "readback" {
		t.Fatal(ls, err)
	}
	response, err = readProcess(ctx, readTestCommand(t, ctx, ""), readRequest{Diagnose: &apkgo.DiagnoseJob{Config: cfg, Package: "com.deep"}})
	if err != nil || response.Diagnose.Stores[0].Probes[0].Detail != "com.deep" {
		t.Fatal(response, err)
	}
}
func TestReadWorkerDeadlineStopsUncancellableAuthentication(t *testing.T) {
	released := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { defer r.Body.Close(); <-released }))
	defer server.Close()
	defer close(released)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	cfg := &config.Config{Stores: map[string]map[string]string{"script.account": {}}}
	started := time.Now()
	_, err := readProcess(ctx, readTestCommand(t, ctx, server.URL), readRequest{Listing: &apkgo.ListingJob{Config: cfg, Package: "com.block"}})
	if err == nil || ctx.Err() == nil || time.Since(started) > 3*time.Second {
		t.Fatal("read worker did not respect deadline", err)
	}
}
