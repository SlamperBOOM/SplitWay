package store

import (
	"errors"
	"testing"
)

func TestSettingsDefaultsAndUpdate(t *testing.T) {
	r := &SettingsRepo{Store: New(t.TempDir())}
	s, err := r.Get()
	if err != nil || s != (Settings{Language: "system", UpdateCheck: "unset"}) {
		t.Fatalf("defaults = %+v, %v; want both switches off", s, err)
	}
	if _, err := r.Update(func(s *Settings) error { s.ConnectOnStart = true; s.LastProfileID = "p1"; return nil }); err != nil {
		t.Fatal(err)
	}
	// A failing change saves nothing.
	if _, err := r.Update(func(s *Settings) error { s.LastProfileID = "p2"; return errors.New("no") }); err == nil {
		t.Fatal("want the change error")
	}
	s, err = r.Get()
	if err != nil || !s.ConnectOnStart || s.StartWithWindows || s.LastProfileID != "p1" {
		t.Fatalf("after update = %+v, %v", s, err)
	}
}

// A settings document stored by 0.2.x (only the v1 fields) loads with the feature 003 defaults.
func TestSettingsV1DocumentGetsNewDefaults(t *testing.T) {
	st := New(t.TempDir())
	if err := st.Save(settingsDoc, settingsVersion, map[string]any{"startWithWindows": true, "lastProfileId": "p1"}); err != nil {
		t.Fatal(err)
	}
	s, err := (&SettingsRepo{Store: st}).Get()
	if err != nil {
		t.Fatal(err)
	}
	want := Settings{StartWithWindows: true, LastProfileID: "p1", Language: "system", UpdateCheck: "unset"}
	if s != want {
		t.Fatalf("got %+v, want %+v", s, want)
	}
}

func TestAutoDownloadRequiresLocalOptIn(t *testing.T) {
	dir := t.TempDir()
	r := &SettingsRepo{Store: New(dir)}
	if err := r.Store.Save(settingsDoc, settingsVersion, map[string]string{"updateCheck": "on"}); err != nil {
		t.Fatal(err)
	}
	s, err := r.Get()
	if err != nil || s.AutoDownload {
		t.Fatalf("legacy checks enabled downloads: %+v, %v", s, err)
	}
	if _, err := r.Update(func(s *Settings) error { s.AutoDownload = true; return nil }); err != nil {
		t.Fatal(err)
	}
	s, err = (&SettingsRepo{Store: New(dir)}).Get()
	if err != nil || !s.AutoDownload || s.PresetUpdates {
		t.Fatalf("after restart: %+v, %v", s, err)
	}
}

func TestReleaseScheduleAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	r := &SettingsRepo{Store: New(dir)}
	const legacyAttempt = "2026-12-10T10:00:00+03:00"
	if err := r.Store.Save(settingsDoc, settingsVersion, map[string]string{
		"updateCheck": "on", "lastUpdateCheck": legacyAttempt,
	}); err != nil {
		t.Fatal(err)
	}
	s, err := r.Get()
	if err != nil || s.LastUpdateCheck != legacyAttempt || s.LastUpdateSuccess != "" ||
		s.UpdateFailureCount != 0 || s.UpdateRetryAfter != "" {
		t.Fatalf("legacy attempt was lost or treated as a success: %+v, %v", s, err)
	}
	want, err := r.Update(func(s *Settings) error {
		s.LastUpdateSuccess = "2026-12-09T15:00:00.012Z"
		s.UpdateFailureCount = 2
		s.UpdateRetryAfter = "2026-12-10T09:00:00Z"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	restarted := &SettingsRepo{Store: New(dir)}
	if got, err := restarted.Get(); err != nil || got != want {
		t.Fatalf("schedule after restart: %+v, %v", got, err)
	}
	for name, change := range map[string]func(*Settings){
		"negative":    func(s *Settings) { s.UpdateFailureCount = -1 },
		"too many":    func(s *Settings) { s.UpdateFailureCount = 3 },
		"bad success": func(s *Settings) { s.LastUpdateSuccess = "yesterday" },
		"bad retry":   func(s *Settings) { s.UpdateRetryAfter = "later" },
		"local time":  func(s *Settings) { s.LastUpdateSuccess = legacyAttempt },
		"local retry": func(s *Settings) { s.UpdateRetryAfter = legacyAttempt },
	} {
		if _, err := restarted.Update(func(s *Settings) error { change(s); return nil }); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	if got, err := restarted.Get(); err != nil || got != want {
		t.Fatalf("invalid update changed stored schedule: %+v, %v", got, err)
	}
}

func TestRestoredSettingsKeepLocalUpdateSchedule(t *testing.T) {
	local := Settings{
		Language: "system", UpdateCheck: "on", AutoDownload: true,
		LastUpdateCheck: "2026-12-10T10:15:00Z", LastUpdateSuccess: "2026-12-09T14:00:00Z",
		UpdateFailureCount: 2, UpdateRetryAfter: "2026-12-10T12:15:00Z",
	}
	other := Settings{Language: "ru", UpdateCheck: "off", LastUpdateCheck: "2026-12-10T10:30:00Z"}
	for _, pair := range [][2]Settings{{local, other}, {other, local}} {
		want := pair[0]
		want.Language = pair[1].Language
		if got := pair[0].RestoredSettings(pair[1], nil); got != want {
			t.Errorf("restored settings = %+v, want %+v", got, want)
		}
	}
}

func TestSettingsValidate(t *testing.T) {
	ok := Settings{Language: "ru", UpdateCheck: "on", SkippedVersion: "0.4.1", LastUpdateCheck: "2026-12-05T10:00:00Z"}
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid settings: %v", err)
	}
	for name, s := range map[string]Settings{
		"language":        {Language: "de", UpdateCheck: "on"},
		"updateCheck":     {Language: "en", UpdateCheck: "sometimes"},
		"skippedVersion":  {Language: "en", UpdateCheck: "on", SkippedVersion: "v1.2"},
		"lastUpdateCheck": {Language: "en", UpdateCheck: "on", LastUpdateCheck: "yesterday"},
	} {
		if err := s.Validate(); err == nil {
			t.Errorf("bad %s accepted: %+v", name, s)
		}
	}
	// Update refuses to save invalid settings.
	r := &SettingsRepo{Store: New(t.TempDir())}
	if _, err := r.Update(func(s *Settings) error { s.Language = "de"; return nil }); err == nil {
		t.Fatal("Update saved language de")
	}
}
