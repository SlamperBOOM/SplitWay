package main

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"splitway/internal/ipc"
	"splitway/internal/profile"
	"splitway/internal/session"
	"splitway/internal/store"
)

func st(s session.State, attempt int) session.Status {
	return session.Status{State: s, ProfileID: "p1", Attempt: attempt}
}

func syncedSnapshot(state session.State) Snapshot {
	return Snapshot{
		Link:     Link{Up: true},
		Status:   st(state, 0),
		Settings: store.Settings{Language: "en"},
		synced:   true,
	}
}

func TestConnectionNoteReadiness(t *testing.T) {
	off, on := syncedSnapshot(session.Disconnected), syncedSnapshot(session.Connected)
	down, waiting := off, off
	down.Link.Up = false
	waiting.synced = false
	for _, tc := range []struct {
		name       string
		prev, next Snapshot
		want       bool
	}{
		{"ready", off, on, true},
		{"startup", Snapshot{}, on, false},
		{"empty previous", syncedSnapshot(""), on, false},
		{"empty next", on, syncedSnapshot(""), false},
		{"repeat", on, on, false},
		{"service lost", on, down, false},
		{"service back", down, on, false},
		{"link up before refresh", waiting, on, false},
		{"no settings yet", on, waiting, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := readyForConnectionNote(tc.prev, tc.next); got != tc.want {
				t.Fatalf("ready = %v, want %v", got, tc.want)
			}
			if n, ok := notification(tc.prev, tc.next, "en"); !tc.want && ok {
				t.Fatalf("unexpected notification before a valid transition: %+v", n)
			}
		})
	}
}

func TestConnectionNotesAfterLinkUp(t *testing.T) {
	old, current := &ipc.Client{}, &ipc.Client{}
	v := &VPN{c: current, snap: syncedSnapshot(session.Connected)}
	v.setLink(Link{})
	v.setLink(Link{Up: true})
	v.applyRefresh(old, 0, v.Snapshot().Settings, syncedSnapshot(session.Disconnected))
	if s := v.Snapshot(); s.synced || s.Status.State != session.Connected {
		t.Fatal("link up or a late reply from the old pipe restored readiness")
	}

	// An event can overtake the status query while refresh is fetching settings.
	v.event("session.state", json.RawMessage(`{"state":"Disconnected"}`))
	before := v.Snapshot()
	v.applyRefresh(current, 0, v.Snapshot().Settings, syncedSnapshot(session.Connected))
	after := v.Snapshot()
	if readyForConnectionNote(before, after) || !after.synced || after.Status.State != session.Disconnected {
		t.Fatal("first refresh must silently adopt the latest state")
	}
	v.event("session.state", json.RawMessage(`{"state":"Connected"}`))
	if !readyForConnectionNote(after, v.Snapshot()) {
		t.Fatal("missed the first transition after refresh")
	}
}

// Exercise the GUI listener without displaying a real toast or changing Windows settings.
func TestConnectionNoteDelivery(t *testing.T) {
	c := &ipc.Client{}
	var attempts []string
	v := &VPN{c: c, submitNotice: func(n notifications.NotificationOptions) error {
		attempts = append(attempts, n.Title)
		return errors.New("submission failed")
	}}
	v.OnChange(v.notifyChange)
	v.setLink(Link{Up: true})
	v.applyRefresh(c, 0, store.Settings{}, syncedSnapshot(session.Connected))
	if len(attempts) != 0 {
		t.Fatal("opening the GUI during an active session sent a notification")
	}

	// A delayed settings reply must not undo changes made while refresh was in flight.
	prev := v.Snapshot()
	v.change(func(s *Snapshot) {
		s.Settings.MuteNotifications = true
		s.Settings.Language = "ru"
	})
	v.applyRefresh(c, v.stateVersion, prev.Settings, prev)
	v.event("session.state", json.RawMessage(`{"state":"Disconnected"}`))
	if len(attempts) != 0 || !v.Snapshot().Settings.MuteNotifications {
		t.Fatal("muted disconnect or stale settings")
	}
	v.change(func(s *Snapshot) { s.Settings.MuteNotifications = false })
	v.event("session.state", json.RawMessage(`{"state":"Connected"}`))
	v.event("session.state", json.RawMessage(`{"state":"Connected"}`))
	if v.Snapshot().Status.State != session.Connected {
		t.Fatal("failed notification changed the connected state")
	}
	v.change(func(s *Snapshot) { s.Settings.Language = "en" })
	v.event("session.state", json.RawMessage(`{"state":"Disconnected"}`))
	if v.Snapshot().Status.State != session.Disconnected {
		t.Fatal("failed notification changed the disconnected state")
	}
	want := []string{"VPN подключён", "VPN disconnected"}
	if notificationsDisabled() {
		want = nil // Windows opt-out is checked before submitNotice.
	}
	if !slices.Equal(attempts, want) {
		t.Fatalf("submission attempts %q, want %q", attempts, want)
	}
}

// Sample focus at the transition. A later blur must not replay a suppressed notice.
func TestConnectionNoteFocus(t *testing.T) {
	for _, tc := range []struct {
		name      string
		from, to  session.State
		active    bool
		wantCheck bool
		wantSend  bool
	}{
		{"focused connect", session.Connecting, session.Connected, true, true, false},
		{"focused fast connect", session.Disconnected, session.Connected, true, true, false},
		{"focused disconnect", session.Connected, session.Disconnected, true, true, false},
		{"background connect", session.Connecting, session.Connected, false, true, true},
		{"background disconnect", session.Connected, session.Disconnected, false, true, true},
		{"focused loss", session.Connected, session.Reconnecting, true, false, true},
		{"focused recovery", session.Reconnecting, session.Connected, true, false, true},
		{"focused failure", session.Connecting, session.Failed, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			active, checks, sends := tc.active, 0, 0
			v := &VPN{
				snap: syncedSnapshot(tc.from),
				windowActive: func() bool {
					checks++
					return active
				},
				submitNotice: func(notifications.NotificationOptions) error {
					sends++
					return nil
				},
			}
			v.OnChange(v.notifyChange)
			v.change(func(s *Snapshot) { s.Status = st(tc.to, 0) })
			active = !active
			v.change(func(s *Snapshot) { s.Settings.Language = "ru" })
			if checks > 1 || (checks == 1) != tc.wantCheck {
				t.Fatalf("checked window %d times, want check %v", checks, tc.wantCheck)
			}
			wantSend := tc.wantSend && !notificationsDisabled()
			if sends > 1 || (sends == 1) != wantSend || v.Snapshot().Status.State != tc.to {
				t.Fatalf("sent %d, want send %v, state %s", sends, wantSend, v.Snapshot().Status.State)
			}
		})
	}
}

func testNotification(prev, next session.Status, killSwitch, muted bool, lang string) (Note, bool) {
	before, after := syncedSnapshot(prev.State), syncedSnapshot(next.State)
	before.Status, after.Status = prev, next
	after.Settings.MuteNotifications, after.Settings.Language = muted, lang
	after.Profiles = []ipc.ProfileInfo{{Profile: profile.Profile{ID: next.ProfileID, KillSwitch: killSwitch}}}
	return notification(before, after, lang)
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
		{"failed", st(session.Reconnecting, 3), failed, false, false, "Connection failed", []string{"wrong password"}},
		{"failed at first connect", st(session.Connecting, 0), failed, false, false, "Connection failed", []string{"wrong password"}},
		{"next attempt", st(session.Reconnecting, 1), st(session.Reconnecting, 2), true, false, "", nil},
		{"muted", st(session.Connected, 0), st(session.Reconnecting, 1), true, true, "", nil},
		{"muted failure", st(session.Reconnecting, 3), failed, false, true, "", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			n, ok := testNotification(c.prev, c.next, c.killSwitch, c.muted, "en")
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

func TestConnectionNotifications(t *testing.T) {
	connected := Note{Title: "VPN connected", Body: "Connection established.", backgroundOnly: true}
	for _, tc := range []struct {
		name     string
		from, to session.State
		lang     string
		muted    bool
		want     Note
	}{
		{"normal connect", session.Connecting, session.Connected, "en", false, connected},
		{"fast connect", session.Disconnected, session.Connected, "en", false, connected},
		{"connect ru", session.Connecting, session.Connected, "ru", false, Note{Title: "VPN подключён", Body: "Подключение установлено.", backgroundOnly: true}},
		{"muted connect", session.Connecting, session.Connected, "ru", true, Note{}},
		{"muted fast connect", session.Disconnected, session.Connected, "en", true, Note{}},
		{"already connected", session.Connected, session.Connected, "en", false, Note{}},
		{"failed to connected", session.Failed, session.Connected, "en", false, Note{}},
		{"only restored", session.Reconnecting, session.Connected, "en", false, Note{Title: "Connection restored", Body: "The VPN is back."}},
		{"user disconnect", session.Connected, session.Disconnected, "en", false, Note{Title: "VPN disconnected", Body: "Connection closed.", backgroundOnly: true}},
		{"disconnect ru", session.Connected, session.Disconnected, "ru", false, Note{Title: "VPN отключён", Body: "Соединение завершено.", backgroundOnly: true}},
		{"muted disconnect", session.Connected, session.Disconnected, "en", true, Note{}},
		{"already disconnected", session.Disconnected, session.Disconnected, "en", false, Note{}},
		{"cancel connect", session.Connecting, session.Disconnected, "ru", false, Note{}},
		{"cancel reconnect", session.Reconnecting, session.Disconnected, "en", false, Note{}},
		{"clear failure", session.Failed, session.Disconnected, "ru", false, Note{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prev, next := syncedSnapshot(tc.from), syncedSnapshot(tc.to)
			next.Settings.Language, next.Settings.MuteNotifications = tc.lang, tc.muted
			got, ok := notification(prev, next, tc.lang)
			if got != tc.want || ok != (tc.want != Note{}) {
				t.Fatalf("notification = %+v, %v, want %+v", got, ok, tc.want)
			}
		})
	}
}

func TestNotificationRussian(t *testing.T) {
	failed := session.Status{State: session.Failed, LastError: &session.ErrorInfo{Code: "AUTH_FAILED", Message: "wrong password"}}
	n, ok := testNotification(st(session.Connecting, 0), failed, false, false, "ru")
	if !ok || n.Title != "Не удалось подключиться" || strings.Contains(n.Body, "wrong password") {
		t.Fatalf("ru failed note %+v", n)
	}
	n, _ = testNotification(st(session.Connected, 0), st(session.Reconnecting, 1), true, false, "ru")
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
