package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

var accountKey = regexp.MustCompile(`^[a-z][a-z0-9_-]*(\.[a-zA-Z0-9_-]+)?$`)

func validAccountKey(name string) bool { return accountKey.MatchString(name) }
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
func listingPaths(r PublishRequest) []string {
	if r.Listing == nil {
		return nil
	}
	paths := []string{}
	for _, name := range r.Stores {
		if l := r.Listing.Resolve(name); l != nil {
			if l.Icon != "" {
				paths = append(paths, l.Icon)
			}
			paths = append(paths, l.Screenshots...)
		}
	}
	return paths
}
func ReadTextFile(path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return "", fmt.Errorf("请选择不超过 1 MB 的文本文件")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("无法读取文本文件")
	}
	return string(data), nil
}
func safeListingDirectory(root, id string) string { return filepath.Join(root, "listing-assets", id) }
