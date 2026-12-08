package desktop

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/KevinGong2013/apkgo/v4/pkg/store"
)

// Keep this separate from the upload interface: test/demo engines cannot fall
// back to the real network implementation when they lack an auditor.
type auditEngine interface {
	QueryAudit(context.Context, string, map[string]string, store.AuditQuery) (store.AuditResult, bool)
}

func submissionReviewVerified(a Attempt, result store.AuditResult) bool {
	// Honor is the existing adapter that actually uses the per-submission ID.
	if baseStore(a.Store) == "honor" && a.ExternalID != "" {
		return true
	}
	if a.VersionCode != 0 && result.VersionCode != 0 {
		return a.VersionCode == result.VersionCode
	}
	return a.VersionName != "" && result.VersionName != "" && a.VersionName == result.VersionName
}

func tencentApplicationReviewFinished(a *Attempt) bool {
	r := a.Review
	return baseStore(a.Store) == "tencent" && r != nil && r.Scope == "application" &&
		(r.ApplicationState == string(store.AuditApproved) || r.ApplicationState == string(store.AuditRejected))
}

func applyReviewResult(a *Attempt, result store.AuditResult) {
	r := a.Review
	r.VersionName, r.VersionCode = result.VersionName, result.VersionCode
	r.State = string(result.State)
	if r.State == "" {
		r.State = "unknown"
	}
	r.Detail = result.Detail
	r.ApplicationState, r.ApplicationDetail = "", ""
	// An absent build on Google Play is an unknown result for the exact
	// track/version requested. The adapter never returns a different release.
	playVersionMissing := baseStore(a.Store) == "googleplay" && !a.needsGooglePlayTarget() &&
		result.State == store.AuditUnknown && result.VersionCode == 0
	if submissionReviewVerified(*a, result) || playVersionMissing {
		r.Scope = "submission"
		return
	}
	r.Scope = "application"
	r.ApplicationState, r.ApplicationDetail = r.State, result.Detail
	r.State = "unknown"
	r.Detail = "商店仅返回当前应用状态，无法确认本次提交的审核结果。"
	wrongCode := a.VersionCode != 0 && result.VersionCode != 0 && a.VersionCode != result.VersionCode
	wrongName := (a.VersionCode == 0 || result.VersionCode == 0) && a.VersionName != "" && result.VersionName != "" && a.VersionName != result.VersionName
	if wrongCode || wrongName {
		r.Detail = "商店返回的是其他版本，不能确认本次提交的审核状态。"
	}
}

// Correct old cached task-level states that had no attribution metadata.
// Preserve the user's stopped/running preference; do not silently resume a watch.
func normalizeLegacyReview(a *Attempt) bool {
	r := a.Review
	if r == nil || r.Scope != "" || r.CheckedAt == "" || r.State == "pending" || r.State == "unsupported" {
		return false
	}
	applyReviewResult(a, store.AuditResult{State: store.AuditState(r.State), Detail: r.Detail, VersionName: r.VersionName, VersionCode: r.VersionCode})
	return true
}

// StartAuditMonitor is called only after the real/demo engine has been selected.
// A nonpositive interval keeps the service's configured interval.
// One bounded worker handles both automatic and manual requests independently
// of the upload task's context, and is cancelled and joined before closing SQLite.
func (s *Service) StartAuditMonitor(interval time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.auditStop != nil || s.closing {
		return
	}
	if interval > 0 {
		s.auditInterval = interval
	}
	s.auditWake = make(chan struct{}, 1)
	s.auditRevision = map[string]uint64{}
	ctx, cancel := context.WithCancel(context.Background())
	s.auditStop = cancel
	s.auditWG.Add(1)
	go s.auditLoop(ctx)
}

func (s *Service) SetAuditWatching(id, name string, watching bool) error {
	return s.scheduleAudit(id, name, &watching, nil)
}
func (s *Service) RefreshAudit(id, name string) error {
	return s.scheduleAudit(id, name, nil, nil)
}

type googlePlayAuditTarget struct {
	track       string
	versionCode int32
}

func (s *Service) RefreshGooglePlayAudit(id, name, track string, versionCode int32) error {
	target := googlePlayAuditTarget{track: strings.TrimSpace(track), versionCode: versionCode}
	return s.scheduleAudit(id, name, nil, &target)
}

func (a Attempt) needsGooglePlayTarget() bool {
	return baseStore(a.Store) == "googleplay" && (a.Track == "" || a.VersionCode <= 0)
}

const missingPlayTarget = "请在「立即查询」中补充提交时的 Google Play 轨道和版本号。"

func (s *Service) scheduleAudit(id, name string, watching *bool, target *googlePlayAuditTarget) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || s.auditStop == nil {
		return fmt.Errorf("审核监听尚未启动")
	}
	j := s.jobs[id]
	if j == nil || (j.Kind != "publish" && j.Kind != "audit") || j.Request.DryRun {
		return fmt.Errorf("只有正式提交成功的商店可以查询审核")
	}
	if target != nil && (j.Kind != "publish" || baseStore(name) != "googleplay") {
		return fmt.Errorf("只有 Google Play 正式提交记录可以补充轨道和版本号")
	}
	updated := cloneJob(*j)
	for k := range updated.Attempts {
		a := &updated.Attempts[k]
		if a.Store != name {
			continue
		}
		if a.State != "succeeded" {
			return fmt.Errorf("该商店尚未提交成功")
		}
		missingTarget := a.needsGooglePlayTarget()
		if target != nil {
			if target.track == "" || target.versionCode <= 0 {
				return fmt.Errorf("请填写提交时的轨道和正整数版本号")
			}
			if (a.Track != "" && a.Track != target.track) || (a.VersionCode > 0 && a.VersionCode != target.versionCode) {
				return fmt.Errorf("轨道或版本号与已保存的提交记录不一致")
			}
			a.Track, a.VersionCode = target.track, target.versionCode
		}
		if a.needsGooglePlayTarget() && (watching == nil || *watching) {
			return errors.New(missingPlayTarget)
		}
		if a.Review == nil {
			a.Review = &ReviewStatus{State: "pending"}
		}
		r := a.Review
		if baseStore(a.Store) == "googleplay" && watching == nil && !missingTarget && (r.Pending || r.Checking) {
			return nil
		}
		if (watching == nil || *watching) && j.Kind == "publish" && baseStore(a.Store) == "googleplay" && r.State == "unsupported" {
			r.State, r.Detail, r.Error = "pending", "", ""
		}
		r.Checking = false
		if watching != nil {
			r.Watching = *watching
			r.Pending = *watching
		} else {
			// Manual refresh does not silently resume a stopped watch.
			r.Pending = true
			if r.Notification != nil && r.Notification.Attempts >= 3 {
				r.Notification.Attempts = 0
				r.Notification.NextAt = now()
				r.NotificationError = ""
			}
		}
		r.NextCheckAt = ""
		if r.Pending || r.Watching {
			r.NextCheckAt = now()
		}
		syncAuditJob(&updated)
		if err := s.db.saveJob(updated); err != nil {
			return err
		}
		*j = updated
		key := id + "/" + name
		s.auditRevision[key]++
		if s.auditActive == key && s.auditCancel != nil {
			s.auditCancel()
		}
		select {
		case s.auditWake <- struct{}{}:
		default:
		}
		s.notify("job.changed", id)
		return nil
	}
	return fmt.Errorf("任务中没有此商店")
}

type auditWork struct {
	id        string
	attempt   Attempt
	pkg       PackageInput
	profileID string
	revision  uint64
	engine    auditEngine
}

func (s *Service) nextAudit() *auditWork {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return nil
	}
	var selected *auditWork
	var earliest time.Time
	for _, j := range s.jobs {
		if (j.Kind != "publish" && j.Kind != "audit") || j.Request.DryRun {
			continue
		}
		for _, a := range j.Attempts {
			r := a.Review
			if a.State != "succeeded" || r == nil || (!r.Watching && !r.Pending) || r.Checking {
				continue
			}
			due, _ := time.Parse(time.RFC3339Nano, r.NextCheckAt)
			if due.After(time.Now()) || (selected != nil && !due.Before(earliest)) {
				continue
			}
			engine, _ := s.engine.(auditEngine)
			selected = &auditWork{id: j.ID, attempt: a, pkg: j.Request.Packages[a.Region], profileID: j.Request.ProfileID, revision: s.auditRevision[j.ID+"/"+a.Store], engine: engine}
			earliest = due
		}
	}
	if selected != nil {
		// Work only needs immutable submission hints, never a pointer into live state.
		selected.attempt.Review = nil
		for k := range s.jobs[selected.id].Attempts {
			if s.jobs[selected.id].Attempts[k].Store == selected.attempt.Store {
				s.jobs[selected.id].Attempts[k].Review.Checking = true
			}
		}
		syncAuditJob(s.jobs[selected.id])
	}
	return selected
}

func (s *Service) auditLoop(ctx context.Context) {
	defer s.auditWG.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if work := s.nextAudit(); work != nil {
			s.runAudit(ctx, *work)
			continue
		}
		if work := s.nextReviewNotification(); work != nil {
			s.runReviewNotification(ctx, *work)
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.auditWake:
		}
	}
}

func (s *Service) queryAudit(ctx context.Context, work auditWork) (result store.AuditResult, supported bool, channels []Channel) {
	defer func() {
		if recover() != nil {
			result = store.AuditResult{Store: work.attempt.Store, Error: "审核查询发生内部错误，将稍后重试"}
			supported = true
		}
	}()
	result = store.AuditResult{Store: work.attempt.Store}
	if work.attempt.needsGooglePlayTarget() {
		result.Error = missingPlayTarget
		return result, true, nil
	}
	if work.engine == nil {
		return result, false, nil
	}
	if work.pkg.PackageName == "" {
		result.Error = "历史缺少包名，无法定位审核记录"
		return result, true, nil
	}
	p, err := s.db.profile(work.profileID)
	if err != nil {
		result.Error = "商店配置已删除，无法读取商店凭证"
		return result, true, nil
	}
	for _, c := range p.Channels {
		if c.Store != work.attempt.Store {
			continue
		}
		c.Region = work.attempt.Region
		channels = []Channel{c}
		// A query owns its credential directory, separate from uploads and other watches.
		cfg, cleanup, err := s.materialize("audit-"+work.id, c.Store, work.pkg, channels)
		defer cleanup()
		if err != nil {
			result.Error = err.Error()
			return result, true, channels
		}
		q := store.AuditQuery{Package: work.pkg.PackageName, ExternalID: work.attempt.ExternalID, VersionName: work.attempt.VersionName, VersionCode: work.attempt.VersionCode}
		storeConfig := maps.Clone(cfg.Stores[c.Store])
		if baseStore(c.Store) == "googleplay" {
			storeConfig["track"] = work.attempt.Track
		}
		result, supported = work.engine.QueryAudit(ctx, baseStore(c.Store), storeConfig, q)
		return result, supported, channels
	}
	result.Error = "该商店账号已从配置删除"
	return result, true, nil
}

func (s *Service) runAudit(parent context.Context, work auditWork) {
	ctx, cancel := context.WithTimeout(parent, time.Minute)
	key := work.id + "/" + work.attempt.Store
	s.mu.Lock()
	if s.closing || s.auditRevision[key] != work.revision {
		s.mu.Unlock()
		cancel()
		return
	}
	s.auditActive, s.auditCancel = key, cancel
	s.mu.Unlock()
	s.notify("job.changed", work.id)
	result, supported, channels := s.queryAudit(ctx, work)
	cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.auditActive, s.auditCancel = "", nil
	if s.closing || s.auditRevision[key] != work.revision {
		return
	}
	settings, settingsErr := s.Settings()
	j := s.jobs[work.id]
	updated := cloneJob(*j)
	for k := range updated.Attempts {
		a := &updated.Attempts[k]
		if a.Store != work.attempt.Store {
			continue
		}
		r := a.Review
		previousKey := r.NotificationKey
		previousLabel := reviewNotificationLabel(r)
		// Existing cached reviews form a baseline, not an upgrade-time blast.
		if previousKey == "" && r.CheckedAt != "" {
			previousKey = reviewNotificationKey(r)
		}
		r.Checking, r.Pending = false, false
		r.CheckedAt = now()
		r.Error = redact(result.Error, channels)
		if !supported {
			r.State, r.Detail, r.Error = "unsupported", "该商店尚不支持审核状态查询", ""
			r.Scope, r.ApplicationState, r.ApplicationDetail = "", "", ""
			r.Watching = false
		} else if result.Error == "" {
			r.Failures = 0
			result.Detail = redact(result.Detail, channels)
			applyReviewResult(a, result)
			if j.Kind == "audit" {
				r.Scope = "application"
				r.State = string(result.State)
				r.Detail = "按包名查询当前应用状态，不关联某次提交。"
				r.ApplicationState, r.ApplicationDetail = string(result.State), result.Detail
			}
			verifiedTerminal := (r.Scope == "submission" || j.Kind == "audit") && store.AuditState(r.State).Resolved()
			if verifiedTerminal || tencentApplicationReviewFinished(a) {
				r.Watching = false
			}
			key := reviewNotificationKey(r)
			if key != "" {
				if key != previousKey {
					r.Notification = nil
					r.NotificationError = ""
					if settingsErr == nil && settings.FeishuWebhookURL != "" && j.Kind == "publish" &&
						shouldNotifyReview(reviewNotificationState(r)) && s.reviewNotificationIsCurrent(j, *a, r.Scope) {
						r.Notification = newReviewNotification(r, key, previousLabel)
					}
				}
				r.NotificationKey = key
			}
		} else if a.needsGooglePlayTarget() {
			r.Watching = false
		} else {
			// Preserve the last known status, and retry transient query errors with backoff.
			r.Failures++
		}
		r.NextCheckAt = ""
		if r.Watching {
			delay := s.auditInterval
			for i := 0; i < r.Failures && i < 6; i++ {
				delay *= 2
			}
			if delay > time.Hour {
				delay = time.Hour
			}
			r.NextCheckAt = time.Now().Add(delay).UTC().Format(time.RFC3339Nano)
		}
	}
	syncAuditJob(&updated)
	if err := s.db.saveJob(updated); err == nil {
		*j = updated
	} else {
		// Avoid a hot loop when persistence fails; keep a retryable in-memory state.
		for k := range j.Attempts {
			if j.Attempts[k].Store == work.attempt.Store {
				j.Attempts[k].Review.Checking = false
				j.Attempts[k].Review.Error = "审核结果保存失败，将稍后重试"
				j.Attempts[k].Review.NextCheckAt = time.Now().Add(s.auditInterval).UTC().Format(time.RFC3339Nano)
			}
		}
	}
	s.notify("job.changed", work.id)
}
