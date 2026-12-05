package main

import (
	"testing"

	"customvpnclient/internal/session"
)

func TestTrayLook(t *testing.T) {
	v := &VPN{} // no service: the kill switch lookup fails, so Reconnecting falls back to "wait"
	for st, want := range map[session.State]string{
		session.Connected:    "go",
		session.Connecting:   "wait",
		session.Reconnecting: "wait",
		session.Failed:       "blocked",
		session.Disconnected: "off",
	} {
		got := v.trayLook(&session.StateEvent{State: st})
		if got != want {
			t.Errorf("%s: got %q, want %q", st, got, want)
		}
		if _, err := trayIcons.ReadFile("icons/tray-" + got + ".ico"); err != nil {
			t.Errorf("%s: %v", st, err)
		}
		if trayLabels[st] == "" {
			t.Errorf("%s has no tray label", st)
		}
	}
	if _, err := trayIcons.ReadFile("icons/tray-down.ico"); err != nil {
		t.Errorf("service down: %v", err)
	}
}
