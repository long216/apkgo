package desktop

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/KevinGong2013/apkgo/v4/pkg/apkgo"
)

type storageFaultEngine struct {
	*fakeEngine
	service *Service
}

func TestInitialPublicationRollsBackCheckWhenInsertFails(t *testing.T) {
	s, _, req := fixture(t)
	s.engine = &fakeEngine{}
	preID, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	if pre := waitJob(t, s, preID); pre.State != "succeeded" {
		t.Fatal(pre.State, pre.Error)
	}
	_, err = s.db.db.Exec(`CREATE TRIGGER fail_publication_insert BEFORE INSERT ON jobs
 WHEN json_extract(NEW.body, '$.request.dry_run') = 0
 BEGIN SELECT RAISE(FAIL, 'simulated storage failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	req.DryRun, req.PreflightID = false, preID
	if _, err = s.Start(req); err == nil {
		t.Fatal("publication started despite failed insert")
	}
	if rows, err := s.db.jobs(); err != nil || len(rows) != 0 {
		t.Fatal("failed publication left an orphan preflight", rows, err)
	}
	if _, err = s.db.db.Exec("DROP TRIGGER fail_publication_insert"); err != nil {
		t.Fatal(err)
	}
	id, err := s.Start(req)
	if err != nil {
		t.Fatal("failed insert consumed the temporary preflight", err)
	}
	if j := waitJob(t, s, id); j.State != "succeeded" {
		t.Fatal(j.State, j.Error)
	}
}

func (e *storageFaultEngine) Run(ctx context.Context, j apkgo.Job) (*apkgo.Result, error) {
	result, err := e.fakeEngine.Run(ctx, j)
	if !j.DryRun {
		_, err = e.service.db.db.Exec(`CREATE TRIGGER fail_job_write BEFORE UPDATE ON jobs BEGIN SELECT RAISE(FAIL, 'simulated storage failure'); END`)
	}
	return result, err
}

func TestStorageFailureStopsNextGroupAndRecoversKnownResults(t *testing.T) {
	s, _, req := fixture(t)
	engine := &storageFaultEngine{fakeEngine: &fakeEngine{}, service: s}
	s.engine = engine
	preID, _ := s.Start(req)
	waitJob(t, s, preID)
	req.DryRun, req.PreflightID = false, preID
	live, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, s, live)
	if j.PersistenceError == "" || j.Attempts[0].State != "succeeded" || j.Attempts[1].State != "cancelled" {
		t.Fatal("known success lost or next group not stopped", j)
	}
	engine.mu.Lock()
	count := len(engine.calls)
	engine.mu.Unlock()
	if count != 3 {
		t.Fatal("unscheduled overseas group ran", count)
	}
	page := s.QueryHistory(HistoryQuery{})
	if len(page.Items) != 1 || page.Items[0].Warning != persistenceWarning || !page.Items[0].Attention {
		t.Fatal("storage failure not visible", page)
	}
	req.DryRun, req.PreflightID = true, ""
	if _, err := s.Start(req); err == nil || !strings.Contains(err.Error(), "保存失败") {
		t.Fatal("new upload allowed despite unsaved history", err)
	}
	if _, err := s.db.db.Exec("DROP TRIGGER fail_job_write"); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushPendingWrites(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewService(s.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Close()
	j, _ = reloaded.GetJob(live)
	if j.Attempts[0].State != "succeeded" || j.PersistenceError == "" || j.State == "running" {
		t.Fatal("recovered result not persisted", j)
	}
}

func TestCancelStillReachesCoreWhenRecordingCancellationFails(t *testing.T) {
	s, _, req := fixture(t)
	engine := &fakeEngine{}
	s.engine = engine
	preID, _ := s.Start(req)
	waitJob(t, s, preID)
	engine.block = true
	req.DryRun, req.PreflightID = false, preID
	live, err := s.Start(req)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		engine.mu.Lock()
		count := len(engine.calls)
		engine.mu.Unlock()
		if count == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("engine did not start")
		}
		time.Sleep(time.Millisecond)
	}
	_, err = s.db.db.Exec(`CREATE TRIGGER fail_job_write BEFORE UPDATE ON jobs BEGIN SELECT RAISE(FAIL, 'simulated storage failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Cancel(live); err == nil {
		t.Fatal("storage failure not reported")
	}
	j := waitJob(t, s, live)
	if j.State == "running" || j.PersistenceError == "" {
		t.Fatal("cancel did not reach engine", j)
	}
	_, _ = s.db.db.Exec("DROP TRIGGER fail_job_write")
	if err := s.FlushPendingWrites(); err != nil {
		t.Fatal(err)
	}
}
