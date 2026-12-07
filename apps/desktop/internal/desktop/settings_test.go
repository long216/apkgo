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
	if err := s.SetCloseToTray(false); err != nil {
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

func TestSavingRuntimeAndFeishuSettingsSeparately(t *testing.T) {
	s, _, _ := fixture(t)
	const originalURL = "https://open.feishu.cn/open-apis/bot/v2/hook/12345678-1234-4234-8234-123456789012"
	const updatedURL = "https://open.feishu.cn/open-apis/bot/v2/hook/12345678-1234-4234-8234-123456789013"
	settings := Settings{TimeoutSeconds: 913, CloseToTray: true, FeishuWebhookURL: originalURL}
	if err := s.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCloseToTray(false); err != nil {
		t.Fatal(err)
	}
	settings.CloseToTray = false
	if got, err := s.Settings(); err != nil || got != settings {
		t.Fatal("saving runtime changed other settings", got, err)
	}
	if err := s.SaveFeishuWebhook(" " + updatedURL + " "); err != nil {
		t.Fatal(err)
	}
	settings.FeishuWebhookURL = updatedURL
	if got, err := s.Settings(); err != nil || got != settings {
		t.Fatal("saving Webhook changed other settings", got, err)
	}
	if err := s.SaveFeishuWebhook(""); err != nil {
		t.Fatal(err)
	}
	settings.FeishuWebhookURL = ""
	if got, err := s.Settings(); err != nil || got != settings {
		t.Fatal("clearing Webhook changed other settings", got, err)
	}
}
