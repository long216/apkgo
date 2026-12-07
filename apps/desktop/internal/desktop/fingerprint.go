package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"

	"github.com/KevinGong2013/apkgo/v4/pkg/config"
)

// Hash each file once per operation; several accounts can share a large APK.
// Only the selected account, its package and common release settings contribute
// to its fingerprint. Neither credentials nor fingerprints cross the GUI bridge.
func scopedFingerprints(ctx context.Context, p Profile, r PublishRequest) (map[string]string, map[string]error, error) {
	result := map[string]string{}
	fileErrors := map[string]error{}
	digests := map[string]string{}
	for _, name := range r.Stores {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		scoped := accountRequest(r, name)
		channels, err := selectedChannels(p, scoped)
		if err != nil {
			return nil, nil, err
		}
		region := scoped.Bindings[name]
		pkg := scoped.Packages[region]
		if fileErrors[region] != nil {
			continue
		}
		scoped.PreflightID, scoped.DryRun = "", false
		body, err := json.Marshal(struct {
			Request  PublishRequest
			Channels []Channel
			Hooks    config.HookConfig
		}{scoped, channels, config.HookConfig{}})
		if err != nil {
			return nil, nil, err
		}
		h := sha256.New()
		h.Write(body)
		for i, path := range []string{pkg.Path, pkg.Path64} {
			if i == 1 && path == "" {
				continue
			}
			digest, ok := digests[path]
			if !ok {
				if err = localFile(path); err != nil {
					fileErrors[region] = err
					break
				}
				f, e := os.Open(path)
				if e != nil {
					fileErrors[region] = e
					break
				}
				fileHash := sha256.New()
				_, e = copyWithContext(ctx, fileHash, f)
				f.Close()
				if ctx.Err() != nil {
					return nil, nil, ctx.Err()
				}
				if e != nil {
					fileErrors[region] = e
					break
				}
				digest = hex.EncodeToString(fileHash.Sum(nil))
				digests[path] = digest
			}
			h.Write([]byte(digest))
		}
		if fileErrors[region] == nil {
			result[name] = hex.EncodeToString(h.Sum(nil))
		}
	}
	return result, fileErrors, nil
}
