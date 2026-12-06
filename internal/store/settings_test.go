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
