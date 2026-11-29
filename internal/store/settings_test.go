package store

import (
	"errors"
	"testing"
)

func TestSettingsDefaultsAndUpdate(t *testing.T) {
	r := &SettingsRepo{Store: New(t.TempDir())}
	s, err := r.Get()
	if err != nil || s != (Settings{}) {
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
