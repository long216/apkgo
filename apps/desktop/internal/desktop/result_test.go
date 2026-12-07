package desktop

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/KevinGong2013/apkgo/v4/pkg/apkgo"
	"github.com/KevinGong2013/apkgo/v4/pkg/store"
	"github.com/KevinGong2013/apkgo/v4/pkg/uploader"
)

func TestRedactionPreservesIdentifiersAndHidesSecrets(t *testing.T) {
	channels := []Channel{{Credentials: map[string]string{
		"app_id": "123", "track": "production", "client_secret": "secret-value",
		"service_account": `{"private_key":"private-key-value","client_email":"sa@example.com"}`,
	}}}
	got := redact("release 123 in production secret-value private-key-value sa@example.com", channels)
	if !strings.Contains(got, "release 123 in production") {
		t.Fatal("non-secret identifiers damaged", got)
	}
	for _, secret := range []string{"secret-value", "private-key-value", "sa@example.com"} {
		if strings.Contains(got, secret) {
			t.Fatal("secret not hidden", secret)
		}
	}
}

type eventEngine struct {
	fakeEngine
	recorded chan struct{}
}

func (e *eventEngine) Run(ctx context.Context, j apkgo.Job) (*apkgo.Result, error) {
	result := &store.UploadResult{Store: j.Stores[0], Success: true, ExternalID: "release-123", Category: store.CategoryAuthFailed, DurationMs: 42}
	j.Progress.MarkDone(result.Store, true, "", 42*time.Millisecond)
	j.Events(uploader.Event{Type: uploader.EventStoreEnd, Store: result.Store, Result: result})
	close(e.recorded)
	<-ctx.Done() // Another store is still running; group result has not returned.
	return nil, ctx.Err()
}

func TestStoreResultPersistedBeforeGroupReturns(t *testing.T) {
	s, p, req := fixture(t)
	p.Channels[0].Credentials["app_id"] = "123"
	if _, err := s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	req.Bindings["desktopglobal"] = "domestic"
	e := &eventEngine{recorded: make(chan struct{})}
	s.engine = e
	id, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-e.recorded:
	case <-time.After(3 * time.Second):
		t.Fatal("store event did not arrive")
	}
	jobs, err := s.db.jobs()
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if j.ID != id {
			continue
		}
		if j.State != "running" {
			t.Fatal("group already finished")
		}
		a := j.Attempts[0]
		if a.State != "succeeded" || a.ExternalID != "release-123" || a.Category != string(store.CategoryAuthFailed) || a.DurationMs != 42 {
			t.Fatal("incomplete persisted store result", a)
		}
	}
	if err := s.Cancel(id); err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, s, id)
	if j.Attempts[0].ExternalID != "release-123" || j.Attempts[0].State != "succeeded" {
		t.Fatal("cancellation lost success", j)
	}
}
