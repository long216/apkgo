package desktop

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type HistoryQuery struct {
	Profile string `json:"profile"`
	Keyword string `json:"keyword"`
	Kind    string `json:"kind"`
	State   string `json:"state"`
	Quick   string `json:"quick"`
	From    string `json:"from"`
	To      string `json:"to"`
	Offset  int    `json:"offset"`
	Limit   int    `json:"limit"`
	KeepID  string `json:"keep_id,omitempty"`
}
type HistoryAccount struct {
	JobID         string        `json:"job_id"`
	PackageName   string        `json:"package_name"`
	PackageKind   string        `json:"package_kind"`
	Attempt       Attempt       `json:"attempt"`
	RetryCheck    *HistoryCheck `json:"retry_check,omitempty"`
	PreflightID   string        `json:"preflight_id,omitempty"`
	PreflightOnly bool          `json:"preflight_only,omitempty"`
}
type HistoryCheck struct {
	JobID   string  `json:"job_id"`
	Attempt Attempt `json:"attempt"`
	Error   string  `json:"error,omitempty"`
}
type HistorySummary struct {
	ID               string           `json:"id"`
	ProfileID        string           `json:"profile_id"`
	ProfileName      string           `json:"profile_name"`
	Kind             string           `json:"kind"`
	State            string           `json:"state"`
	CreatedAt        string           `json:"created_at"`
	ActivityAt       string           `json:"activity_at"`
	Accounts         []HistoryAccount `json:"accounts"`
	Records          int              `json:"records"`
	ActiveID         string           `json:"active_id"`
	ActiveKind       string           `json:"active_kind"`
	Cancelling       bool             `json:"cancelling"`
	PreflightID      string           `json:"preflight_id"`
	Watching         bool             `json:"watching"`
	Attention        bool             `json:"attention"`
	Warning          string           `json:"warning"`
	PersistenceError string           `json:"persistence_error,omitempty"`
}
type HistoryPage struct {
	Items    []HistorySummary `json:"items"`
	Total    int              `json:"total"`
	Retained *HistorySummary  `json:"retained,omitempty"`
}

func historyRoot(j *Job, jobs map[string]*Job) string {
	seen := map[string]bool{}
	for j != nil {
		if seen[j.ID] { // Corrupt legacy cycles still have a deterministic identity.
			ids := []string{}
			for id := range seen {
				ids = append(ids, id)
			}
			slices.Sort(ids)
			return ids[0]
		}
		seen[j.ID] = true
		parent := j.ParentID
		if parent == "" && j.Kind == "publish" && !j.Request.DryRun {
			parent = j.Request.PreflightID
		}
		if jobs[parent] == nil {
			return j.ID
		}
		j = jobs[parent]
	}
	return ""
}
func historyGroups(jobs map[string]*Job) map[string][]*Job {
	groups := map[string][]*Job{}
	for _, j := range jobs {
		root := historyRoot(j, jobs)
		groups[root] = append(groups[root], j)
	}
	for _, group := range groups {
		slices.SortFunc(group, func(a, b *Job) int {
			if a.CreatedAt == b.CreatedAt {
				return strings.Compare(b.ID, a.ID)
			}
			return strings.Compare(b.CreatedAt, a.CreatedAt)
		})
	}
	return groups
}
func auditQueryState(attempts []Attempt) string {
	failed, completed, pending, cancelled, checking := 0, 0, 0, 0, false
	for _, a := range attempts {
		r := a.Review
		if r != nil && !r.Pending && !r.Checking && !r.Watching && r.CheckedAt == "" {
			cancelled++
			continue
		}
		if r == nil || r.Pending || r.Checking || r.CheckedAt == "" {
			pending++
			checking = checking || (r != nil && r.Checking)
			continue
		}
		if r.Error != "" {
			failed++
		} else {
			completed++
		}
	}
	if pending > 0 {
		if checking {
			return "running"
		}
		return "queued"
	}
	if failed > 0 {
		if completed > 0 {
			return "partial_failed"
		}
		return "failed"
	}
	if cancelled > 0 {
		if completed > 0 {
			return "partial_failed"
		}
		return "cancelled"
	}
	return "succeeded"
}
func syncAuditJob(j *Job) {
	if j.Kind != "audit" {
		return
	}
	j.State = auditQueryState(j.Attempts)
	if j.State == "queued" || j.State == "running" {
		j.FinishedAt = ""
	} else {
		for _, a := range j.Attempts {
			if a.Review != nil && a.Review.CheckedAt > j.FinishedAt {
				j.FinishedAt = a.Review.CheckedAt
			}
		}
	}
}

// Confirmation is scoped to an account. A newer attempt for another account
// must not consume or supersede this account's successful preflight.
func accountPreflight(group []*Job, name string) string {
	for _, j := range group {
		if j.Kind != "publish" {
			continue
		}
		for _, a := range j.Attempts {
			if a.Store != name {
				continue
			}
			if j.Request.DryRun && j.State == "succeeded" && a.State == "succeeded" {
				return j.ID
			}
			return ""
		}
	}
	return ""
}

func formalPublication(j *Job) bool {
	return j.Kind == "publish" && !j.Request.DryRun
}

func historySummary(id string, group []*Job) HistorySummary {
	latest := group[0]
	h := HistorySummary{ID: id, ProfileID: latest.Request.ProfileID, ProfileName: latest.ProfileName, Kind: latest.Kind, CreatedAt: group[len(group)-1].CreatedAt, ActivityAt: latest.CreatedAt, Records: len(group), Accounts: []HistoryAccount{}}
	for _, j := range group {
		if j.PersistenceError != "" {
			h.PersistenceError = j.PersistenceError
			h.Attention = true
		}
	}
	formal := slices.ContainsFunc(group, formalPublication)
	seen := map[string]bool{}
	checks := map[string]*HistoryCheck{}
	warningChecked := false
	for _, j := range group {
		if formalPublication(j) {
			h.CreatedAt = j.CreatedAt
		}
		if j.Kind != "audit" && j.State == "running" {
			h.ActiveID = j.ID
			h.ActiveKind = j.Kind
			if j.Kind == "publish" && j.Request.DryRun {
				h.ActiveKind = "preflight"
			}
			h.Cancelling = j.Cancelling
		}
		if formal && j.Kind == "publish" && j.Request.DryRun {
			for _, a := range j.Attempts {
				// Only a check newer than this account's latest formal attempt.
				if seen[a.Store] || checks[a.Store] != nil {
					continue
				}
				a.Review, a.Listing = nil, nil
				checks[a.Store] = &HistoryCheck{JobID: j.ID, Attempt: a, Error: j.Error}
				h.Attention = h.Attention || a.State == "failed" || a.State == "cancelled" || a.State == "interrupted" || j.Error != ""
			}
			continue
		}
		if formal && j.Kind != "publish" {
			continue
		}
		if !warningChecked && (j.Error != "" || j.NotificationError != "") {
			h.Warning = strings.SplitN(j.Error, "\n", 2)[0]
			if j.NotificationError != "" {
				if h.Warning != "" {
					h.Warning += "；"
				}
				h.Warning += j.NotificationError
			}
			if len([]rune(h.Warning)) > 160 {
				h.Warning = string([]rune(h.Warning)[:160]) + "…"
			}
		}
		warningChecked = true
		for _, a := range j.Attempts {
			if seen[a.Store] {
				continue
			}
			seen[a.Store] = true
			// Summaries contain only short result text, not logs, images or release parameters.
			a.Error = strings.SplitN(a.Error, "\n", 2)[0]
			if len([]rune(a.Error)) > 160 {
				a.Error = string([]rune(a.Error)[:160]) + "…"
			}
			h.Attention = h.Attention || len(a.HookWarnings) > 0
			a.Listing = nil
			if a.Review != nil {
				r := *a.Review
				r.Error = strings.SplitN(r.Error, "\n", 2)[0]
				a.Review = &r
				h.Watching = h.Watching || r.Watching
				h.Attention = h.Attention || r.Error != "" || r.NotificationError != "" || r.State == "rejected" || r.ApplicationState == "rejected"
			}
			pkg := j.Request.Packages[a.Region]
			h.Accounts = append(h.Accounts, HistoryAccount{JobID: j.ID, PackageName: pkg.PackageName, PackageKind: strings.TrimPrefix(strings.ToLower(filepath.Ext(pkg.Path)), "."), Attempt: a, RetryCheck: checks[a.Store]})
		}
	}
	// A partially submitted preflight still has accounts awaiting submission.
	if formal {
		for _, j := range group {
			if j.Kind != "publish" || !j.Request.DryRun {
				continue
			}
			for _, a := range j.Attempts {
				if seen[a.Store] {
					continue
				}
				seen[a.Store] = true
				pkg := j.Request.Packages[a.Region]
				h.Accounts = append(h.Accounts, HistoryAccount{JobID: j.ID, PackageName: pkg.PackageName, PackageKind: strings.TrimPrefix(strings.ToLower(filepath.Ext(pkg.Path)), "."), Attempt: a, PreflightOnly: true})
			}
		}
	}
	for i := range h.Accounts {
		a := &h.Accounts[i]
		a.PreflightID = accountPreflight(group, a.Attempt.Store)
		if a.PreflightID != "" && h.PreflightID == "" {
			h.PreflightID = a.PreflightID
		}
	}
	success, failed, interrupted, cancelled := 0, 0, 0, 0
	for _, a := range h.Accounts {
		if a.PreflightOnly && a.Attempt.State == "succeeded" {
			continue
		}
		switch a.Attempt.State {
		case "succeeded":
			success++
		case "failed":
			failed++
		case "interrupted":
			interrupted++
		case "cancelled":
			cancelled++
		}
	}
	h.State = "succeeded"
	if failed+interrupted+cancelled > 0 {
		if success > 0 {
			h.State = "partial_failed"
		} else if failed > 0 {
			h.State = "failed"
		} else if interrupted > 0 {
			h.State = "interrupted"
		} else {
			h.State = "cancelled"
		}
	}
	if h.Kind == "audit" {
		h.State = auditQueryState(latest.Attempts)
	}
	if h.ActiveID != "" {
		h.State = "running"
	}
	h.Attention = h.Attention || h.Warning != "" || failed+interrupted+cancelled > 0 || h.State == "failed" || h.State == "partial_failed"
	if h.PersistenceError != "" {
		h.Warning = h.PersistenceError
	}
	slices.SortStableFunc(h.Accounts, func(a, b HistoryAccount) int {
		needs := func(a HistoryAccount) bool {
			return len(a.Attempt.HookWarnings) > 0 || (a.RetryCheck != nil && (a.RetryCheck.Attempt.State == "failed" || a.RetryCheck.Error != "")) || a.Attempt.State == "failed" || a.Attempt.State == "interrupted" || a.Attempt.State == "cancelled" || (a.Attempt.Review != nil && (a.Attempt.Review.Error != "" || a.Attempt.Review.NotificationError != "" || a.Attempt.Review.State == "rejected" || a.Attempt.Review.ApplicationState == "rejected"))
		}
		if needs(a) == needs(b) {
			return strings.Compare(a.Attempt.Store, b.Attempt.Store)
		}
		if needs(a) {
			return -1
		}
		return 1
	})
	return h
}
func (s *Service) QueryHistory(q HistoryQuery) HistoryPage {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := []HistorySummary{}
	var retained *HistorySummary
	for id, group := range historyGroups(s.jobs) {
		h := historySummary(id, group)
		if id == q.KeepID {
			copy := h
			retained = &copy
		}
		if q.Profile != "" && h.ProfileID != q.Profile {
			continue
		}
		if q.Kind == "other" {
			if h.Kind == "publish" {
				continue
			}
		} else if q.Kind != "" {
			if h.Kind != q.Kind {
				continue
			}
		} else if h.Kind != "publish" {
			continue
		}
		if q.State != "" && h.State != q.State {
			continue
		}
		date := strings.SplitN(h.CreatedAt, "T", 2)[0]
		if parsed, err := time.Parse(time.RFC3339Nano, h.CreatedAt); err == nil {
			date = parsed.Local().Format("2006-01-02")
		}
		if q.From != "" && date < q.From {
			continue
		}
		if q.To != "" && date > q.To {
			continue
		}
		if q.Quick == "active" && h.ActiveID == "" && h.State != "running" && h.State != "queued" {
			continue
		}
		if q.Quick == "confirm" && h.PreflightID == "" {
			continue
		}
		if q.Quick == "attention" && !h.Attention {
			continue
		}
		if q.Quick == "watching" && !h.Watching {
			continue
		}
		search := h.ProfileName
		for _, a := range h.Accounts {
			search += " " + a.PackageName + " " + a.Attempt.Account + " " + a.Attempt.Store
		}
		if q.Keyword != "" && !strings.Contains(strings.ToLower(search), strings.ToLower(strings.TrimSpace(q.Keyword))) {
			continue
		}
		items = append(items, h)
	}
	slices.SortFunc(items, func(a, b HistorySummary) int {
		priority := func(h HistorySummary) int {
			initialAudit := h.Kind == "audit" && slices.ContainsFunc(h.Accounts, func(a HistoryAccount) bool { return a.Attempt.Review == nil || a.Attempt.Review.CheckedAt == "" })
			if h.ActiveID != "" || (initialAudit && (h.State == "running" || h.State == "queued")) {
				return 2
			}
			if h.PreflightID != "" {
				return 1
			}
			return 0
		}
		if priority(a) != priority(b) {
			return priority(b) - priority(a)
		}
		if a.ActivityAt == b.ActivityAt {
			return strings.Compare(a.ID, b.ID)
		}
		return strings.Compare(b.ActivityAt, a.ActivityAt)
	})
	page := HistoryPage{Total: len(items), Items: []HistorySummary{}, Retained: retained}
	if q.Limit < 1 || q.Limit > 100 {
		q.Limit = 20
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	if q.Offset >= len(items) {
		return page
	}
	end := min(q.Offset+q.Limit, len(items))
	page.Items = items[q.Offset:end]
	for _, h := range page.Items {
		if h.ID == q.KeepID {
			page.Retained = nil
		}
	}
	return page
}
func (s *Service) HistoryDetails(id string) ([]Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	group := historyGroups(s.jobs)[id]
	if len(group) == 0 {
		return nil, fmt.Errorf("任务组不存在")
	}
	result := []Job{}
	for _, j := range group {
		result = append(result, cloneJob(*j))
	}
	return result, nil
}

// Only editor-selected jobs and the live publication cross the GUI bridge.
func (s *Service) WorkspaceJobs(ids []string) []Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	wanted := map[string]bool{s.active: true}
	for _, id := range ids {
		wanted[id] = true
	}
	result := []Job{}
	if s.preflight != nil && wanted[s.preflight.ID] {
		result = append(result, cloneJob(*s.preflight))
	}
	for _, j := range s.jobs {
		if wanted[j.ID] {
			result = append(result, cloneJob(*j))
		} else if j.Kind == "publish" && !j.Request.DryRun && wanted[j.Request.PreflightID] {
			result = append(result, Job{ID: j.ID, Kind: j.Kind, Request: PublishRequest{PreflightID: j.Request.PreflightID}})
		}
	}
	return result
}

func (s *Service) RetryHistory(id string, names []string) (string, error) {
	s.mu.Lock()
	group := historyGroups(s.jobs)[id]
	if len(group) == 0 || len(names) == 0 {
		s.mu.Unlock()
		return "", fmt.Errorf("请选择失败账号")
	}
	h := historySummary(id, group)
	allowed := map[string]bool{}
	for _, a := range h.Accounts {
		if a.Attempt.State == "failed" || a.Attempt.State == "interrupted" || a.Attempt.State == "cancelled" {
			allowed[a.Attempt.Store] = true
		}
	}
	for _, name := range names {
		if !allowed[name] {
			s.mu.Unlock()
			return "", fmt.Errorf("只能重试当前失败或中断的账号")
		}
	}
	base := ""
	var req PublishRequest
	for i := len(group) - 1; i >= 0; i-- {
		if group[i].Kind == "publish" && !group[i].Request.DryRun {
			base = group[i].ID
			req = cloneJob(*group[i]).Request
			break
		}
	}
	s.mu.Unlock()
	if base == "" {
		return "", fmt.Errorf("请先正式发布，预检查不能当作发布重试")
	}
	// Individual submissions may be different jobs; their shared request maps
	// retain the original package bindings. Validate current outcomes in start.
	req.Stores = slices.Clone(names)
	req.DryRun, req.PreflightID = true, ""
	return s.start(req, base, "publish")
}
