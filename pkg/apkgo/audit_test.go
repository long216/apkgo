package apkgo

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KevinGong2013/apkgo/v4/pkg/config"
	"github.com/KevinGong2013/apkgo/v4/pkg/store"
)

func TestAuditVersionCode(t *testing.T) {
	// A small Harmony package uses the same audit metadata path as an APK.
	file := filepath.Join(t.TempDir(), "test.hap")
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	entry, err := z.Create("pack.info")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte(`{"summary":{"app":{"bundleName":"com.example.app","version":{"code":42,"name":"1.0"}}}}`)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	const name = "test-audit-version"
	store.RegisterAuditor(name, func(_ context.Context, _ map[string]string, q store.AuditQuery) store.AuditResult {
		return store.AuditResult{VersionCode: q.VersionCode}
	})
	cfg := &config.Config{Stores: map[string]map[string]string{name: {}}}
	for _, tc := range []struct {
		name, pkg, file string
		version, want   int32
		wantErr         string
	}{
		{"explicit", "com.example.app", "", 8, 8, ""},
		{"package overrides file", "com.example.app", "missing.apk", 8, 8, ""},
		{"existing package-only query", "com.example.app", "", 0, 0, ""},
		{"artifact version", "", file, 0, 42, ""},
		{"matching explicit version", "", file, 42, 42, ""},
		{"different artifact version", "", file, 41, 0, "does not match"},
		{"negative version", "com.example.app", "", -1, 0, "must be positive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := QueryAudit(t.Context(), AuditJob{Config: cfg, Package: tc.pkg, APKFile: tc.file, VersionCode: tc.version})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Package != "com.example.app" || len(got.Stores) != 1 || got.Stores[0].VersionCode != tc.want {
				t.Fatalf("report = %+v, want version %d", got, tc.want)
			}
		})
	}
}
