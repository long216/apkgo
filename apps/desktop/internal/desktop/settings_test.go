package desktop

import "testing"

func TestBackgroundSettingsDefaultAndLegacyMigration(t *testing.T) {
	s, _, _ := fixture(t)
	settings, err := s.Settings()
	if err != nil || !settings.CloseToTray || settings.TimeoutSeconds != 600 {
		t.Fatal(settings, err)
	}
	if _, err := s.db.db.Exec(`INSERT INTO settings VALUES(1,'{"timeout_seconds":900}') ON CONFLICT(id) DO UPDATE SET body=excluded.body`); err != nil {
		t.Fatal(err)
	}
	settings, err = s.Settings()
	if err != nil || !settings.CloseToTray || settings.TimeoutSeconds != 900 {
		t.Fatal("legacy settings did not keep default background mode", settings, err)
	}
	settings.CloseToTray = false
	if err := s.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.Settings()
	if err != nil || loaded.CloseToTray || loaded.TimeoutSeconds != 900 {
		t.Fatal("background preference was not saved", loaded, err)
	}
	if err := s.SaveSettings(Settings{TimeoutSeconds: 0, CloseToTray: true}); err == nil {
		t.Fatal("invalid timeout accepted")
	}
	loaded, _ = s.Settings()
	if loaded.CloseToTray {
		t.Fatal("failed settings save changed preference")
	}
}
