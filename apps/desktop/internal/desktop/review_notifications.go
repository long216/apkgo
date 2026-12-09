package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

var auditStateNames = map[string]string{"reviewing": "审核中", "approved": "审核通过", "rejected": "审核驳回", "withdrawn": "已撤回"}

func shouldNotifyReview(state string) bool {
	return state == "approved" || state == "rejected"
}

func reviewNotificationState(r *ReviewStatus) string {
	if r == nil {
		return ""
	}
	if r.Scope == "application" {
		return r.ApplicationState
	}
	if r.Scope == "submission" {
		return r.State
	}
	return ""
}
func reviewNotificationKey(r *ReviewStatus) string {
	state := reviewNotificationState(r)
	if auditStateNames[state] == "" {
		return ""
	}
	data, _ := json.Marshal([]any{r.Scope, state, r.VersionName, r.VersionCode})
	return string(data)
}
func newReviewNotification(r *ReviewStatus, key string) *ReviewNotification {
	detail := r.Detail
	if r.Scope == "application" {
		detail = r.ApplicationDetail
	}
	return &ReviewNotification{Key: key, Scope: r.Scope, State: reviewNotificationState(r), Detail: detail, VersionName: r.VersionName, VersionCode: r.VersionCode, NextAt: now()}
}

type reviewNotificationWork struct {
	job     Job
	attempt Attempt
	notice  ReviewNotification
}

// Call with mu held. Tencent's application status is shared by submissions
// using the same configured account and package. Only the latest successful
// submission can notify about that shared status.
func (s *Service) reviewNotificationIsCurrent(j *Job, a Attempt, scope string) bool {
	if scope != "application" || baseStore(a.Store) != "tencent" {
		return true
	}
	packageName := j.Request.Packages[a.Region].PackageName
	created, _ := time.Parse(time.RFC3339Nano, j.CreatedAt)
	for _, other := range s.jobs {
		if other.ID == j.ID || other.Request.ProfileID != j.Request.ProfileID || !formalPublication(other) {
			continue
		}
		otherCreated, _ := time.Parse(time.RFC3339Nano, other.CreatedAt)
		if otherCreated.Before(created) || (otherCreated.Equal(created) && other.ID < j.ID) {
			continue
		}
		for _, published := range other.Attempts {
			if published.Store == a.Store && published.State == "succeeded" && other.Request.Packages[published.Region].PackageName == packageName {
				return false
			}
		}
	}
	return true
}

func (s *Service) nextReviewNotification() *reviewNotificationWork {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return nil
	}
	if _, demo := s.engine.(demoEngine); demo {
		return nil
	}
	var selected *reviewNotificationWork
	var earliest time.Time
	for _, j := range s.jobs {
		if j.Kind != "publish" || j.Request.DryRun {
			continue
		}
		for _, a := range j.Attempts {
			if a.State != "succeeded" || a.Review == nil || a.Review.Notification == nil {
				continue
			}
			n := a.Review.Notification
			if n.Attempts >= 3 || !s.reviewNotificationIsCurrent(j, a, n.Scope) {
				continue
			}
			due, _ := time.Parse(time.RFC3339Nano, n.NextAt)
			if due.After(time.Now()) || (selected != nil && !due.Before(earliest)) {
				continue
			}
			copy := cloneJob(*j)
			selected = &reviewNotificationWork{job: copy, attempt: a, notice: *n}
			earliest = due
		}
	}
	return selected
}

func (s *Service) reviewCard(work reviewNotificationWork) any {
	j, a, n := work.job, work.attempt, work.notice
	p, _ := s.db.profile(j.Request.ProfileID)
	clean := func(text string) string { return s.cleanNotificationText(j, p.Channels, text) }
	storeName := baseStore(a.Store)
	label := labels[storeName]
	if label == "" {
		label = storeName
	}
	if a.Account != "" {
		label += " · " + a.Account
	} else if a.Store != storeName {
		label += " · " + a.Store
	}
	color := "green"
	if n.State == "rejected" {
		color = "red"
	}
	title := clean(label) + " · "
	if n.Scope == "application" && storeName != "tencent" {
		title += "应用状态 · "
	}
	title += auditStateNames[n.State]
	name, code := n.VersionName, n.VersionCode
	if n.Scope == "submission" {
		if a.VersionName != "" {
			name = a.VersionName
		}
		if a.VersionCode != 0 {
			code = a.VersionCode
		}
	} else if storeName == "tencent" {
		name, code = "", 0
	}
	version := feishuVersion(clean(name), code)
	pkg := clean(j.Request.Packages[a.Region].PackageName)
	profile := clean(j.ProfileName)
	var elements []any
	if version != "" {
		var heading any = plainElement(version)
		if profile != "" {
			heading = feishuColumns(heading, feishuNote(profile))
		}
		elements = append(elements, heading)
	} else if profile != "" {
		if pkg == "" {
			elements = append(elements, feishuNote(profile))
		} else {
			elements = append(elements, feishuColumns(feishuNote(pkg), feishuNote(profile)))
			pkg = ""
		}
	}
	if n.State == "approved" {
		if sale := reviewSaleStatus(storeName, n.Detail); sale != "" {
			var availability any = feishuNote(sale)
			if sale == "已上架" || sale == "已发布" {
				availability = feishuStatus(sale, "green")
			}
			if pkg != "" {
				elements = append(elements, feishuColumns(feishuNote(pkg), availability))
				pkg = ""
			} else {
				elements = append(elements, feishuNote(sale))
			}
		}
	}
	if pkg != "" {
		elements = append(elements, feishuNote(pkg))
	}
	if n.State == "rejected" {
		if detail := reviewRejectionReason(clean(strings.TrimSpace(n.Detail))); detail != "" {
			elements = append(elements, plainElement("驳回原因："+detail))
		}
	}
	if len(elements) == 0 {
		elements = append(elements, plainElement(auditStateNames[n.State]))
	}
	return feishuCard(title, color, elements)
}

func reviewSaleStatus(storeName, detail string) string {
	switch storeName {
	case "vivo":
		_, sale, _ := strings.Cut(detail, "上架状态：")
		switch sale {
		case "已上架", "待上架", "已下架":
			return sale
		}
	case "googleplay":
		switch detail {
		case "RELEASE_LIFECYCLE_STATE_PUBLISHED":
			return "已发布"
		case "RELEASE_LIFECYCLE_STATE_APPROVED_NOT_PUBLISHED":
			return "待发布"
		}
	}
	return ""
}

func reviewRejectionReason(detail string) string {
	switch detail {
	case "审核不通过", "审核驳回", "审核失败", "RELEASE_LIFECYCLE_STATE_NOT_APPROVED":
		return ""
	}
	if strings.HasPrefix(detail, "releaseState=") || strings.HasPrefix(detail, "上架状态：") {
		return ""
	}
	return detail
}

// Network calls run outside mu and use the monitor's shutdown context.
// Newer status changes replace stale pending notices, without replacing reviews.
func (s *Service) runReviewNotification(ctx context.Context, work reviewNotificationWork) {
	settings, err := s.Settings()
	if err != nil {
		err = fmt.Errorf("读取通知设置失败")
	}
	// Reserve each attempt before sending. A disk failure must not cause a hot
	// loop of duplicate remote messages, and shutdown must not block on mu.
	s.mu.Lock()
	j := s.jobs[work.job.ID]
	if s.closing || j == nil {
		s.mu.Unlock()
		return
	}
	reserved := cloneJob(*j)
	found := false
	for k := range reserved.Attempts {
		a := &reserved.Attempts[k]
		if a.Store != work.attempt.Store || a.Review == nil || a.Review.Notification == nil {
			continue
		}
		n := a.Review.Notification
		if n.Key != work.notice.Key || n.Attempts >= 3 || !s.reviewNotificationIsCurrent(j, *a, n.Scope) {
			s.mu.Unlock()
			return
		}
		n.Attempts++
		n.NextAt = time.Now().Add(time.Duration(n.Attempts) * 30 * time.Second).UTC().Format(time.RFC3339Nano)
		found = true
	}
	if !found {
		s.mu.Unlock()
		return
	}
	if saveErr := s.db.saveJob(reserved); saveErr != nil {
		// Throttle in memory while disk is unavailable; do not send an untracked
		// notice. The pending entry on disk is still retryable on next launch.
		for k := range j.Attempts {
			a := &j.Attempts[k]
			if a.Store == work.attempt.Store && a.Review != nil && a.Review.Notification != nil {
				a.Review.Notification.NextAt = time.Now().Add(30 * time.Second).UTC().Format(time.RFC3339Nano)
				a.Review.NotificationError = "审核通知记录保存失败，将稍后重试"
			}
		}
		s.notify("job.changed", j.ID)
		s.mu.Unlock()
		return
	}
	*j = reserved
	s.mu.Unlock()
	if err == nil && settings.FeishuWebhookURL != "" {
		err = s.sendFeishu(ctx, settings.FeishuWebhookURL, s.reviewCard(work))
	}
	if ctx.Err() != nil {
		return
	} // Keep the outbox for the next launch.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return
	}
	j = s.jobs[work.job.ID]
	if j == nil {
		return
	}
	updated := cloneJob(*j)
	for k := range updated.Attempts {
		a := &updated.Attempts[k]
		if a.Store != work.attempt.Store || a.Review == nil {
			continue
		}
		r := a.Review
		if r.Notification == nil || r.Notification.Key != work.notice.Key {
			return
		}
		if err == nil {
			r.Notification, r.NotificationError = nil, ""
		} else {
			r.NotificationError = "审核状态飞书通知失败：" + err.Error()
			if r.Notification.Attempts >= 3 {
				r.NotificationError += "；已停止自动重试，请检查机器人配置"
			} else {
				r.NotificationError += "；将自动重试"
				r.Notification.NextAt = time.Now().Add(time.Duration(r.Notification.Attempts) * 30 * time.Second).UTC().Format(time.RFC3339Nano)
			}
		}
		if err := s.db.saveJob(updated); err == nil {
			*j = updated
		} else {
			j.Attempts[k].Review.NotificationError = "审核通知发送结果保存失败，稍后重试可能产生重复卡片"
		}
		s.notify("job.changed", j.ID)
		return
	}
}
