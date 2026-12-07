package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeArchive(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestConfigExportImportRoundTrip(t *testing.T) {
	s, p, _ := fixture(t)
	p.Channels[0].Credentials["private_key"] = "-----BEGIN PRIVATE KEY-----\nsecret正文\n-----END PRIVATE KEY-----"
	p.Channels[0].Credentials["service_account"] = `{"private_key":"json-secret"}`
	if _, err := s.SaveProfile(p); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "backup.json")
	if err := s.ExportProfiles(path, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var archive configArchive
	if err = json.Unmarshal(data, &archive); err != nil {
		t.Fatal(err)
	}
	if len(archive.Profiles) != 1 || archive.Profiles[0].ID != "" {
		t.Fatal("wrong export", archive)
	}
	for _, field := range []string{"packages", "bindings", "jobs"} {
		if strings.Contains(string(data), `"`+field+`"`) {
			t.Fatal("task data leaked to export")
		}
	}
	// Simulate a file carrying the existing database ID: it must still create a new row.
	archive.Profiles[0].ID = p.ID
	data, _ = json.Marshal(archive)
	count, err := s.ImportProfiles(writeArchive(t, data))
	if err != nil || count != 1 {
		t.Fatal("import failed", count, err)
	}
	list, _ := s.ListProfiles()
	if len(list) != 2 {
		t.Fatal("existing row overwritten", list)
	}
	for _, summary := range list {
		got, err := s.EditProfile(summary.ID)
		if err != nil {
			t.Fatal(err)
		}
		for key, value := range p.Channels[0].Credentials {
			if got.Channels[0].Credentials[key] != value {
				t.Fatalf("credential %s did not round trip", key)
			}
		}
	}
	// Replacing an existing backup also succeeds without appending or truncating.
	if err := s.ExportProfiles(path, []string{p.ID}); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if json.Unmarshal(data, &archive) != nil || len(archive.Profiles) != 1 {
		t.Fatal("single export failed")
	}
}

func TestConfigImportRejectsEntireInvalidArchive(t *testing.T) {
	s, p, _ := fixture(t)
	bad := p
	bad.Channels = []Channel{{Store: "secret-in-invalid-store"}}
	data, _ := json.Marshal(configArchive{Format: "apkgo-desktop-config", Version: 1, Profiles: []Profile{p, bad}})
	count, err := s.ImportProfiles(writeArchive(t, data))
	if err == nil || count != 0 || strings.Contains(err.Error(), "secret-in-invalid-store") {
		t.Fatal("unsafe validation", count, err)
	}
	list, _ := s.ListProfiles()
	if len(list) != 1 {
		t.Fatal("partially imported invalid archive")
	}
	for _, data := range []string{
		`{"format":"other","version":1,"profiles":[]}`,
		`{"format":"apkgo-desktop-config","version":999,"profiles":[]}`,
		`{"format":"apkgo-desktop-config","version":1,"profiles":[]}`,
		`{"secret-value":"malformed-secret"}`,
		`{} {}`,
	} {
		if count, err := s.ImportProfiles(writeArchive(t, []byte(data))); err == nil || count != 0 || strings.Contains(err.Error(), "malformed-secret") {
			t.Fatal("accepted invalid format", err)
		}
	}
}

func TestConfigImportRollsBackDatabaseFailure(t *testing.T) {
	s, p, _ := fixture(t)
	second := p
	second.Name = "reject"
	if _, err := s.db.db.Exec(`CREATE TRIGGER reject_import BEFORE INSERT ON profiles WHEN NEW.name='reject' BEGIN SELECT RAISE(ABORT,'failure'); END`); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(configArchive{Format: "apkgo-desktop-config", Version: 1, Profiles: []Profile{p, second}})
	if count, err := s.ImportProfiles(writeArchive(t, data)); err == nil || count != 0 {
		t.Fatal("expected database failure")
	}
	list, _ := s.ListProfiles()
	if len(list) != 1 {
		t.Fatal("transaction did not roll back")
	}
}

func TestConfigTransferLimitsAndKeepsExistingBackup(t *testing.T) {
	s, _, _ := fixture(t)
	if _, err := s.ImportProfiles(writeArchive(t, []byte(strings.Repeat(" ", maxConfigBytes+1)))); err == nil {
		t.Fatal("accepted oversized file")
	}
	path := writeArchive(t, []byte("existing backup"))
	if err := s.ExportProfiles(path, []string{"missing"}); err == nil {
		t.Fatal("accepted nonexistent profile")
	}
	data, _ := os.ReadFile(path)
	if string(data) != "existing backup" {
		t.Fatal("existing backup was changed on export failure")
	}
}

func TestConfigImportNormalizesMissingAndNullCollections(t *testing.T) {
	s, _, _ := fixture(t)
	data := []byte(`{
	 "format":"apkgo-desktop-config","version":1,
	 "profiles":[
	  {"name":"missing channels"},
	  {"name":"null channels","channels":null},
	  {"name":"missing credentials","channels":[{"store":"desktopcn","account":""}]},
	  {"name":"null credentials","channels":[{"store":"desktopcn","account":"","credentials":null}]}
	 ]
	}`)
	count, err := s.ImportProfiles(writeArchive(t, data))
	if err != nil || count != 4 {
		t.Fatal("import failed", count, err)
	}
	list, err := s.ListProfiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, summary := range list {
		p, err := s.EditProfile(summary.ID)
		if err != nil {
			t.Fatal(err)
		}
		if p.Channels == nil {
			t.Fatal("channels remained null", p.Name)
		}
		for _, channel := range p.Channels {
			if channel.Credentials == nil {
				t.Fatal("credentials remained null", p.Name)
			}
		}
	}
	path := filepath.Join(t.TempDir(), "normalized.json")
	if err := s.ExportProfiles(path, nil); err != nil {
		t.Fatal(err)
	}
	exported, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(exported), `"channels": null`) || strings.Contains(string(exported), `"credentials": null`) {
		t.Fatal("export contains null collections")
	}
}
