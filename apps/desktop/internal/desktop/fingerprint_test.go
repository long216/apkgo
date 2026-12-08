package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
)

func TestScopedConfirmationIgnoresUnselectedPackageAndCredentialsAfterRestart(t *testing.T) {
	s, p, req := fixture(t)
	s.engine = &fakeEngine{}
	preID, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	pre := waitJob(t, s, preID)
	if len(pre.AccountFingerprints) != 2 {
		t.Fatal("account hashes not saved", pre)
	}
	body, _ := json.Marshal(pre)
	if strings.Contains(string(body), "account_fingerprints") || strings.Contains(string(body), "cn-secret") {
		t.Fatal("private hashes or credentials crossed GUI bridge")
	}
	// The first confirmed account persists the check for the remaining accounts.
	req.Stores, req.DryRun, req.PreflightID = []string{"desktopcn"}, false, preID
	live, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, s, live); j.State != "succeeded" {
		t.Fatal(j.State, j.Error)
	}
	if err := os.Remove(req.Packages["domestic"].Path); err != nil {
		t.Fatal(err)
	}
	p.Channels[0].Credentials["token"] = "changed-unselected-account"
	if _, err := s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewService(s.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Close()
	reloaded.engine = &fakeEngine{}
	req.Stores = []string{"desktopglobal"}
	live, err = reloaded.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, reloaded, live); j.State != "succeeded" || len(j.Attempts) != 1 {
		t.Fatal("unrelated account blocked publication", j)
	}
}

func TestScopedConfirmationRejectsSelectedChanges(t *testing.T) {
	for _, change := range []string{"credential", "notes", "timeout", "package", "binding"} {
		t.Run(change, func(t *testing.T) {
			s, p, req := fixture(t)
			engine := &fakeEngine{}
			s.engine = engine
			preID, _ := s.Start(req)
			waitJob(t, s, preID)
			req.Stores, req.DryRun, req.PreflightID = []string{"desktopcn"}, false, preID
			switch change {
			case "credential":
				p.Channels[0].Credentials["token"] = "changed"
				_, _ = s.SaveProfile(p)
			case "notes":
				req.Notes = "changed"
			case "timeout":
				req.TimeoutSeconds = 700
			case "package":
				_ = os.WriteFile(req.Packages["domestic"].Path, []byte("changed"), 0600)
			case "binding":
				req.Bindings["desktopcn"] = "overseas"
			}
			live, err := s.Start(req)
			if err != nil {
				t.Fatal(err)
			}
			if j := waitJob(t, s, live); j.State != "failed" || !strings.Contains(j.Error, "已改变") {
				t.Fatal("selected change was accepted", j)
			}
			engine.mu.Lock()
			defer engine.mu.Unlock()
			if len(engine.calls) != 2 {
				t.Fatal("changed request reached uploader")
			}
		})
	}
}

func TestLegacyConfirmationKeepsFullValidation(t *testing.T) {
	s, p, req := fixture(t)
	s.engine = &fakeEngine{}
	preID, _ := s.Start(req)
	waitJob(t, s, preID)
	pre, _ := s.GetJob(preID)
	fp, _, err := s.fingerprint(p, pre.Request)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.mutate(preID, func(j *Job) { j.AccountFingerprints = nil; j.Fingerprint = fp })
	req.Stores, req.DryRun, req.PreflightID = []string{"desktopglobal"}, false, preID
	live, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	if waitJob(t, s, live).State != "succeeded" {
		t.Fatal("legacy confirmation no longer works")
	}
}

type cancellingReader struct {
	cancel context.CancelFunc
	reads  int
}

func (r *cancellingReader) Read(p []byte) (int, error) {
	r.reads++
	copy(p, "data")
	r.cancel()
	return 4, nil
}

func TestFingerprintCopyStopsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r := &cancellingReader{cancel: cancel}
	var out bytes.Buffer
	if _, err := copyWithContext(ctx, &out, r); err != context.Canceled || r.reads != 1 || out.Len() != 0 {
		t.Fatal("read continued after cancellation", err, r.reads)
	}
	if _, err := copyWithContext(ctx, io.Discard, bytes.NewBufferString("unused")); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestCancelledFingerprintDoesNotReadMissingFiles(t *testing.T) {
	s, p, req := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := scopedFingerprints(ctx, p, req); err != context.Canceled {
		t.Fatal(err)
	}
	if _, _, err := s.fingerprintContext(ctx, p, req); err != context.Canceled {
		t.Fatal(err)
	}
}
