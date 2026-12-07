package googleplay

import (
	"context"
	"fmt"

	"github.com/KevinGong2013/apkgo/v4/pkg/store"
)

func audit(ctx context.Context, cfg map[string]string, q store.AuditQuery) store.AuditResult {
	result := store.AuditResult{Store: "googleplay"}
	if q.VersionCode <= 0 {
		result.Error = "Google Play audit requires a positive version code (pass --version-code or an APK)"
		return result
	}
	if q.Package != cfg["package_name"] {
		result.Error = fmt.Sprintf("requested package %q does not match configured package_name %q", q.Package, cfg["package_name"])
		return result
	}
	s, err := newStore(ctx, cfg)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	return s.auditVersion(ctx, q.VersionCode)
}

// auditVersion reads release summaries for a track without creating a Play edit.
func (s *Store) auditVersion(ctx context.Context, versionCode int32) store.AuditResult {
	result := store.AuditResult{Store: s.Name()}
	var response struct {
		Releases []struct {
			Track           string `json:"track"`
			Lifecycle       string `json:"releaseLifecycleState"`
			ActiveArtifacts []struct {
				VersionCode int32 `json:"versionCode"`
			} `json:"activeArtifacts"`
		} `json:"releases"`
	}
	resp, err := s.client.R().SetContext(ctx).SetPathParam("track", s.track).
		ForceContentType("application/json").SetResult(&response).Get("/tracks/{track}/releases")
	if err := checkResp("list track releases", resp, err); err != nil {
		result.Error = err.Error()
		return result
	}

	var lifecycle string
	var matched bool
	for _, release := range response.Releases {
		if release.Track != s.track {
			continue
		}
		for _, artifact := range release.ActiveArtifacts {
			if artifact.VersionCode != versionCode {
				continue
			}
			if matched && lifecycle != release.Lifecycle {
				result.State = store.AuditUnknown
				result.Detail = fmt.Sprintf("conflicting release states for versionCode %d on track %q", versionCode, s.track)
				return result
			}
			lifecycle, matched = release.Lifecycle, true
			break
		}
	}
	if !matched {
		result.State = store.AuditUnknown
		result.Detail = fmt.Sprintf("versionCode %d not found among releases returned for track %q", versionCode, s.track)
		return result
	}
	result.VersionCode = versionCode
	result.Detail = lifecycle
	switch lifecycle {
	case "RELEASE_LIFECYCLE_STATE_IN_REVIEW":
		result.State = store.AuditReviewing
	case "RELEASE_LIFECYCLE_STATE_NOT_APPROVED":
		result.State = store.AuditRejected
	case "RELEASE_LIFECYCLE_STATE_APPROVED_NOT_PUBLISHED":
		result.State = store.AuditApproved
	case "RELEASE_LIFECYCLE_STATE_PUBLISHED":
		result.State = store.AuditApproved
		result.LiveVersionCode = versionCode
	default:
		result.State = store.AuditUnknown
	}
	return result
}
