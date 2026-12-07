package desktop

import (
	"fmt"
	"regexp"
	"time"
)

var accountKey = regexp.MustCompile(`^[a-z][a-z0-9_-]*(\.[a-zA-Z0-9_-]+)?$`)

func validAccountKey(name string) bool { return accountKey.MatchString(name) }

// OPPO requires release notes for every version submitted through its API.
func requiresReleaseNotes(name string) bool { return baseStore(name) == "oppo" }

func validateRelease(r PublishRequest) error {
	if r.ReleaseTime == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, r.ReleaseTime)
	if err != nil || !t.After(time.Now()) {
		return fmt.Errorf("定时上架时间必须是带时区的未来时间")
	}
	return nil
}
func releaseTime(r PublishRequest) time.Time {
	t, _ := time.Parse(time.RFC3339, r.ReleaseTime)
	return t
}
