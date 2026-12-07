package desktop

import (
	"context"
	"fmt"
	"maps"
	"strings"

	"github.com/KevinGong2013/apkgo/v4/pkg/apkgo"
	"github.com/KevinGong2013/apkgo/v4/pkg/config"
	"github.com/KevinGong2013/apkgo/v4/pkg/store"
)

const adapterPrefix = "desktopadapter_"

func baseStore(name string) string { return strings.SplitN(name, ".", 2)[0] }

// Desktop-only factories retain the full account key in progress/results.
// The original factories often return only their store type, even for instances.
// No core implementation is copied; only identity is adapted.
func init() {
	for _, sc := range store.Schemas() {
		original := sc.Name
		sc.Name = adapterPrefix + original
		store.Register(sc.Name, sc, func(values map[string]string) (store.Store, error) {
			clean := maps.Clone(values)
			name := clean["desktop_original"]
			delete(clean, "desktop_original")
			delete(clean, "_name")
			inner, err := store.Create(original, clean)
			if err != nil {
				return nil, err
			}
			return &accountStore{Store: inner, name: name}, nil
		})
	}
}

type accountStore struct {
	store.Store
	name string
}
type submittedResultKey struct{}

func (s *accountStore) Name() string { return s.name }
func (s *accountStore) Upload(ctx context.Context, req *store.UploadRequest) *store.UploadResult {
	result := s.Store.Upload(ctx, req)
	if result != nil {
		result.Store = s.name
		if result.Success {
			if submitted, ok := ctx.Value(submittedResultKey{}).(func(*store.UploadResult)); ok {
				// Persist submission identity before a potentially slow after hook.
				submitted(result)
			}
		}
	}
	return result
}

func runLocalCore(ctx context.Context, job apkgo.Job) (*apkgo.Result, error) {
	if err := localFile(job.APKFile); err != nil {
		return nil, err
	}
	if job.APKFile64 != "" {
		if err := localFile(job.APKFile64); err != nil {
			return nil, err
		}
	}
	cfg := &config.Config{Hooks: job.Config.Hooks, Stores: map[string]map[string]string{}}
	names := []string{}
	for _, name := range job.Stores {
		key := adapterPrefix + name
		cfg.Stores[key] = maps.Clone(job.Config.Stores[name])
		cfg.Stores[key]["desktop_original"] = name
		names = append(names, key)
	}
	job.Config, job.Stores = cfg, names
	job.Listing, job.ListingFile = nil, ""
	result, err := apkgo.Run(ctx, job)
	if err != nil {
		return result, fmt.Errorf("%s", strings.ReplaceAll(err.Error(), adapterPrefix, ""))
	}
	return result, nil
}
