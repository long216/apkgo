package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KevinGong2013/apkgo/v4/pkg/apkgo"
	"github.com/KevinGong2013/apkgo/v4/pkg/store"
)

func TestAuditRejectsNonPositiveVersionFlag(t *testing.T) {
	flag := auditCmd.Flags().Lookup("version-code")
	version, changed := flagAuditVersionCode, flag.Changed
	t.Cleanup(func() { flagAuditVersionCode, flag.Changed = version, changed })
	for _, value := range []string{"0", "-1"} {
		if err := auditCmd.Flags().Set("version-code", value); err != nil {
			t.Fatal(err)
		}
		if err := auditCmd.RunE(auditCmd, nil); err == nil || !strings.Contains(err.Error(), "--version-code") {
			t.Errorf("--version-code %s returned %v", value, err)
		}
	}
}

func TestAuditLookupErrorExitCode(t *testing.T) {
	version, previousExit := flagAuditVersionCode, exitCode
	t.Cleanup(func() { flagAuditVersionCode, exitCode = version, previousExit })
	for _, tc := range []struct {
		store   string
		version int32
		want    int
	}{
		{"googleplay.beta", 0, 1},
		{"huawei", 25, 1},
		{"huawei", 0, 0},
	} {
		flagAuditVersionCode, exitCode = tc.version, 0
		emitAudit(&apkgo.AuditReport{Stores: []apkgo.AuditStoreResult{
			{AuditResult: store.AuditResult{Store: tc.store, Error: "cannot query"}, Supported: true},
		}})
		if exitCode != tc.want {
			t.Errorf("store %s, version %d: exit %d, want %d", tc.store, tc.version, exitCode, tc.want)
		}
	}
}

func TestAuditWatchDeadline(t *testing.T) {
	const name = "test-audit-deadline"
	store.RegisterAuditor(name, func(ctx context.Context, _ map[string]string, _ store.AuditQuery) store.AuditResult {
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("auditor received a context without a deadline")
		}
		return store.AuditResult{State: store.AuditUnknown}
	})
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(configPath, []byte("stores:\n  "+name+": {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	config, pkg, target, watch, interval, timeout, previousExit := flagConfig, flagAuditPackage, flagAuditStore, flagAuditWatch, flagAuditInterval, flagTimeout, exitCode
	previousContext := auditCmd.Context()
	t.Cleanup(func() {
		flagConfig, flagAuditPackage, flagAuditStore, flagAuditWatch, flagAuditInterval, flagTimeout, exitCode = config, pkg, target, watch, interval, timeout, previousExit
		auditCmd.SetContext(previousContext)
	})
	flagConfig, flagAuditPackage, flagAuditStore = configPath, "com.example.app", name
	flagAuditWatch, flagAuditInterval, flagTimeout, exitCode = true, time.Hour, time.Millisecond, 0
	auditCmd.SetContext(context.Background())
	if err := auditCmd.RunE(auditCmd, nil); err != nil || exitCode != 1 {
		t.Errorf("audit watch returned %v, exit %d, want timeout exit 1", err, exitCode)
	}
}
