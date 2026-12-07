package desktop

import (
	"github.com/KevinGong2013/apkgo/v4/pkg/apk"
	"github.com/KevinGong2013/apkgo/v4/pkg/config"
	"github.com/KevinGong2013/apkgo/v4/pkg/listing"
)

type PackageInput struct {
	Path        string `json:"path"`
	Path64      string `json:"path64"`
	PackageName string `json:"package_name"`
}
type Channel struct {
	Store string `json:"store"`
	// Region is resolved from this task's bindings, never saved in a profile.
	Region      string            `json:"-"`
	Account     string            `json:"account"`
	Credentials map[string]string `json:"credentials"`
}
type Profile struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Channels []Channel `json:"channels"`
	// Retained only to decode old configuration archives; never executed.
	Hooks config.HookConfig `json:"hooks,omitempty"`
}
type ProfileSummary struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Channels int              `json:"channels"`
	Accounts []AccountSummary `json:"accounts"`
}
type AccountSummary struct {
	Store   string `json:"store"`
	Account string `json:"account"`
}
type Field struct {
	Key         string `json:"key"`
	Required    bool   `json:"required"`
	Description string `json:"description"`
	Type        string `json:"type"`
	Label       string `json:"label"`
}
type Schema struct {
	Name                 string  `json:"name"`
	ConsoleURL           string  `json:"console_url"`
	AcceptsAAB           bool    `json:"accepts_aab"`
	Platform             string  `json:"platform"`
	Label                string  `json:"label"`
	UIFields             []Field `json:"ui_fields"`
	Scheduled            bool    `json:"scheduled"`
	CanAudit             bool    `json:"can_audit"`
	RequiresReleaseNotes bool    `json:"requires_release_notes,omitempty"`
}
type PackageInfo struct {
	MetadataWarning string    `json:"metadata_warning,omitempty"`
	Kind            string    `json:"kind"`
	Info            *apk.Info `json:"info"`
	ABIs            []string  `json:"abis"`
	SizeBytes       int64     `json:"size_bytes"`
}
type PublishRequest struct {
	ProfileID      string                  `json:"profile_id"`
	Packages       map[string]PackageInput `json:"packages"`
	Bindings       map[string]string       `json:"bindings"`
	Stores         []string                `json:"stores"`
	Notes          string                  `json:"notes"`
	OverseasNotes  *string                 `json:"overseas_notes,omitempty"`
	TimeoutSeconds int                     `json:"timeout_seconds"`
	DryRun         bool                    `json:"dry_run"`
	PreflightID    string                  `json:"preflight_id"`
	ReleaseTime    string                  `json:"release_time,omitempty"`
	Listing        *listing.File           `json:"listing,omitempty"`
}

func (r PublishRequest) notesForRegion(region string) string {
	if region == "overseas" && r.OverseasNotes != nil {
		return *r.OverseasNotes
	}
	return r.Notes
}

type Attempt struct {
	Store        string        `json:"store"`
	Region       string        `json:"region"`
	Account      string        `json:"account"`
	State        string        `json:"state"`
	Phase        string        `json:"phase"`
	Bytes        int64         `json:"bytes"`
	Total        int64         `json:"total"`
	Error        string        `json:"error"`
	Category     string        `json:"category"`
	DurationMs   int64         `json:"duration_ms"`
	ExternalID   string        `json:"external_id"`
	Track        string        `json:"track,omitempty"`
	VersionName  string        `json:"submitted_version_name,omitempty"`
	VersionCode  int32         `json:"submitted_version_code,omitempty"`
	Review       *ReviewStatus `json:"review,omitempty"`
	Listing      []string      `json:"listing,omitempty"`
	HookWarnings []string      `json:"hook_warnings,omitempty"`
}
type ReviewStatus struct {
	NotificationKey   string              `json:"notification_key,omitempty"`
	Notification      *ReviewNotification `json:"notification,omitempty"`
	NotificationError string              `json:"notification_error,omitempty"`
	State             string              `json:"state"`
	Detail            string              `json:"detail"`
	Error             string              `json:"error"`
	Watching          bool                `json:"watching"`
	Pending           bool                `json:"pending"`
	Checking          bool                `json:"checking"`
	CheckedAt         string              `json:"checked_at"`
	NextCheckAt       string              `json:"next_check_at"`
	VersionName       string              `json:"version_name"`
	VersionCode       int32               `json:"version_code"`
	Failures          int                 `json:"failures"`
	Scope             string              `json:"scope"`
	ApplicationState  string              `json:"application_state"`
	ApplicationDetail string              `json:"application_detail"`
}

// A persisted, credential-free outbox entry; terminal reviews still deliver
// even after polling stops, and outstanding delivery resumes after restart.
type ReviewNotification struct {
	Key         string `json:"key"`
	Previous    string `json:"previous"`
	Scope       string `json:"scope"`
	State       string `json:"state"`
	Detail      string `json:"detail"`
	VersionName string `json:"version_name"`
	VersionCode int32  `json:"version_code"`
	Attempts    int    `json:"attempts"`
	NextAt      string `json:"next_at"`
}
type Job struct {
	ID                string         `json:"id"`
	ParentID          string         `json:"parent_id"`
	ProfileName       string         `json:"profile_name"`
	Kind              string         `json:"kind"`
	State             string         `json:"state"`
	Cancelling        bool           `json:"cancelling"`
	CreatedAt         string         `json:"created_at"`
	FinishedAt        string         `json:"finished_at"`
	Request           PublishRequest `json:"request"`
	Attempts          []Attempt      `json:"attempts"`
	Error             string         `json:"error"`
	NotificationError string         `json:"notification_error,omitempty"`
	// Fingerprint is persisted for confirmation, but never includes credentials.
	Fingerprint         string              `json:"-"`
	AccountFingerprints map[string]string   `json:"-"`
	PersistenceError    string              `json:"persistence_error,omitempty"`
	ListingResult       *apkgoListingReport `json:"listing_result,omitempty"`
}

// Alias defined here so the UI receives the core's complete read-only report.
type apkgoListingReport struct {
	File   string              `json:"file,omitempty"`
	Stores []ListingReadResult `json:"stores"`
}
type ListingReadResult struct {
	Store     string         `json:"store"`
	Supported bool           `json:"supported"`
	Error     string         `json:"error,omitempty"`
	Notes     []string       `json:"notes,omitempty"`
	Fields    listing.Fields `json:"fields"`
}
type ProgressEvent struct {
	JobID  string `json:"job_id"`
	Region string `json:"region"`
	Store  string `json:"store"`
	Phase  string `json:"phase"`
	Bytes  int64  `json:"bytes"`
	Total  int64  `json:"total"`
}
type Settings struct {
	TimeoutSeconds   int    `json:"timeout_seconds"`
	CloseToTray      bool   `json:"close_to_tray"`
	FeishuWebhookURL string `json:"feishu_webhook_url"`
}
