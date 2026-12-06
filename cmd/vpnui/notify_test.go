package main

import (
	"strings"
	"testing"

	"customvpnclient/internal/ipc"
	"customvpnclient/internal/profile"
	"customvpnclient/internal/session"
)

func st(s session.State, attempt int) session.Status {
	return session.Status{State: s, ProfileID: "p1", Attempt: attempt}
}

func TestNotification(t *testing.T) {
	failed := session.Status{State: session.Failed, ProfileID: "p1", LastError: &session.ErrorInfo{Code: "AUTH_FAILED", Message: "wrong password"}}
	for _, c := range []struct {
		name       string
		prev, next session.Status
		killSwitch bool
		muted      bool
		title      string // "" = no note
		body       []string
	}{
		{"lost", st(session.Connected, 0), st(session.Reconnecting, 1), false, false, "Connection lost", []string{"Reconnecting"}},
		{"lost with kill switch", st(session.Connected, 0), st(session.Reconnecting, 1), true, false, "Connection lost", []string{"Reconnecting", "traffic is blocked until the VPN is back"}},
		{"restored", st(session.Reconnecting, 2), st(session.Connected, 0), false, false, "Connection restored", nil},
		{"failed", st(session.Reconnecting, 3), failed, false, false, "Connect failed", []string{"wrong password"}},
		{"failed at first connect", st(session.Connecting, 0), failed, false, false, "Connect failed", []string{"wrong password"}},
		{"next attempt", st(session.Reconnecting, 1), st(session.Reconnecting, 2), true, false, "", nil},
		{"muted", st(session.Connected, 0), st(session.Reconnecting, 1), true, true, "", nil},
		{"muted failure", st(session.Reconnecting, 3), failed, false, true, "", nil},
		{"user disconnect", st(session.Connected, 0), st(session.Disconnected, 0), false, false, "", nil},
		{"user cancels reconnect", st(session.Reconnecting, 2), st(session.Disconnected, 0), true, false, "", nil},
		{"normal connect", st(session.Connecting, 0), st(session.Connected, 0), false, false, "", nil},
		{"unchanged", st(session.Connected, 0), st(session.Connected, 0), false, false, "", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			n, ok := notification(c.prev, c.next, c.killSwitch, c.muted, "en")
			if c.title == "" {
				if ok {
					t.Fatalf("got a note %+v, want none", n)
				}
				return
			}
			if !ok || n.Title != c.title {
				t.Fatalf("got %+v %v, want title %q", n, ok, c.title)
			}
			for _, b := range c.body {
				if !strings.Contains(n.Body, b) {
					t.Errorf("body %q lacks %q", n.Body, b)
				}
			}
			if !c.killSwitch && strings.Contains(n.Body, "blocked") {
				t.Errorf("body %q mentions blocking without the kill switch", n.Body)
			}
		})
	}
}

func TestNotificationRussian(t *testing.T) {
	failed := session.Status{State: session.Failed, LastError: &session.ErrorInfo{Code: "AUTH_FAILED", Message: "wrong password"}}
	n, ok := notification(st(session.Connecting, 0), failed, false, false, "ru")
	if !ok || n.Title != "Не удалось подключиться" || strings.Contains(n.Body, "wrong password") {
		t.Fatalf("ru failed note %+v", n)
	}
	n, _ = notification(st(session.Connected, 0), st(session.Reconnecting, 1), true, false, "ru")
	if n.Title != "Подключение потеряно" || !strings.Contains(n.Body, "Kill switch") {
		t.Fatalf("ru lost note %+v", n)
	}
}

// A failover shows as the profile changing while reconnecting (003 US8, FR-018).
func TestFailoverNote(t *testing.T) {
	ps := []ipc.ProfileInfo{{Profile: profile.Profile{ID: "p1", Name: "Home"}}, {Profile: profile.Profile{ID: "p2", Name: "Office"}}}
	from, to := st(session.Reconnecting, 3), session.Status{State: session.Reconnecting, ProfileID: "p2", Attempt: 4}
	n, ok := failoverNote(from, to, ps, false, "en")
	if !ok || n.Title != "Switched to the backup profile" || !strings.Contains(n.Body, "Home") || !strings.Contains(n.Body, "Office") {
		t.Fatalf("note %+v %v", n, ok)
	}
	if _, ok := failoverNote(from, to, ps, true, "en"); ok {
		t.Error("muted, but a note")
	}
	if _, ok := failoverNote(st(session.Reconnecting, 1), st(session.Reconnecting, 2), ps, false, "en"); ok {
		t.Error("note for another attempt of the same profile")
	}
	if _, ok := failoverNote(session.Status{State: session.Disconnected}, session.Status{State: session.Connecting, ProfileID: "p2"}, ps, false, "en"); ok {
		t.Error("note for a connect the user started")
	}
	if n, _ := failoverNote(from, to, ps, false, "ru"); n.Title != "Переключено на запасной профиль" {
		t.Errorf("ru note %+v", n)
	}
}
