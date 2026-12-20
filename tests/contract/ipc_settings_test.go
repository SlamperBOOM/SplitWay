package contract

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"splitway/internal/ipc"
	"splitway/internal/store"
)

func serve(t *testing.T, r *ipc.Router) *ipc.Client {
	t.Helper()
	name := fmt.Sprintf(`\\.\pipe\Splitway-contract-%s-%d`, t.Name(), time.Now().UnixNano())
	l, err := ipc.Listen(name)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go ipc.NewServer(r).Serve(ctx, l) //nolint:errcheck
	c, err := ipc.Dial(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestIPCSettings(t *testing.T) {
	repo := &store.SettingsRepo{Store: store.New(t.TempDir())}
	var calls []bool
	var fail error
	r := ipc.NewRouter()
	ipc.RegisterSettings(r, repo, func(on bool) error { calls = append(calls, on); return fail }, func(bool) error { return nil })
	c := serve(t, r)

	var s store.Settings
	if err := call(t, c, "settings.get", nil, &s); err != nil || s.StartWithWindows || s.ConnectOnStart {
		t.Fatalf("defaults = %+v, %v; want both off (FR-024)", s, err)
	}
	if err := call(t, c, "settings.set", map[string]bool{"startWithWindows": true}, &s); err != nil || !s.StartWithWindows || s.ConnectOnStart {
		t.Fatalf("set startWithWindows = %+v, %v", s, err)
	}
	// An unchanged value does not touch the logon entry again.
	if err := call(t, c, "settings.set", map[string]bool{"startWithWindows": true, "connectOnStart": true}, &s); err != nil || !s.ConnectOnStart {
		t.Fatalf("set connectOnStart = %+v, %v", s, err)
	}
	if len(calls) != 1 || !calls[0] {
		t.Fatalf("autostart calls = %v, want [true]", calls)
	}
	// A failed autostart change saves nothing.
	fail = errors.New("access denied")
	wantCode(t, call(t, c, "settings.set", map[string]bool{"startWithWindows": false, "connectOnStart": false}, nil), ipc.CodeInternal)
	if s, _ = repo.Get(); !s.StartWithWindows || !s.ConnectOnStart {
		t.Fatalf("after failed set = %+v, want unchanged", s)
	}
	// lastProfileId is the service's to record, not the GUI's.
	wantCode(t, call(t, c, "settings.set", map[string]string{"lastProfileId": "x"}, nil), ipc.CodeBadRequest)
}

// Feature 003 fields (contracts/ipc-additions.md): defaults, partial updates, bad values.
func TestIPCSettingsFeature003(t *testing.T) {
	repo := &store.SettingsRepo{Store: store.New(t.TempDir())}
	r := ipc.NewRouter()
	ipc.RegisterSettings(r, repo, func(bool) error { return nil }, func(bool) error { return nil })
	c := serve(t, r)

	var s store.Settings
	if err := call(t, c, "settings.get", nil, &s); err != nil || s.MuteNotifications || s.Language != "system" || s.UpdateCheck != "unset" || s.SkippedVersion != "" || s.LastUpdateCheck != "" || s.PresetUpdates {
		t.Fatalf("defaults = %+v, %v", s, err)
	}
	set := map[string]any{"muteNotifications": true, "language": "ru", "updateCheck": "on", "skippedVersion": "0.4.0", "lastUpdateCheck": "2026-12-05T10:00:00Z", "presetUpdates": true}
	if err := call(t, c, "settings.set", set, &s); err != nil {
		t.Fatal(err)
	}
	want := store.Settings{MuteNotifications: true, Language: "ru", UpdateCheck: "on", SkippedVersion: "0.4.0", LastUpdateCheck: "2026-12-05T10:00:00Z", PresetUpdates: true}
	if s != want {
		t.Fatalf("after set = %+v, want %+v", s, want)
	}
	// An omitted field keeps its value.
	if err := call(t, c, "settings.set", map[string]any{"language": "en"}, &s); err != nil || s.Language != "en" || !s.MuteNotifications || s.UpdateCheck != "on" || s.SkippedVersion != "0.4.0" || !s.PresetUpdates {
		t.Fatalf("partial set = %+v, %v", s, err)
	}
	// A bad value is BAD_REQUEST and changes nothing.
	for _, bad := range []map[string]any{
		{"language": "de"}, {"updateCheck": "weekly"}, {"skippedVersion": "v1"}, {"lastUpdateCheck": "now"},
		{"language": "ru", "updateCheck": "never"},
	} {
		wantCode(t, call(t, c, "settings.set", bad, nil), ipc.CodeBadRequest)
	}
	if got, _ := repo.Get(); got != s {
		t.Fatalf("after bad sets = %+v, want %+v", got, s)
	}
}

// keepRunning (off by default) sets the service's start type before it is saved: automatic
// when the VPN keeps running after Quit, manual when the GUI starts and stops the service.
func TestIPCSettingsKeepRunning(t *testing.T) {
	repo := &store.SettingsRepo{Store: store.New(t.TempDir())}
	var calls []bool
	var fail error
	r := ipc.NewRouter()
	ipc.RegisterSettings(r, repo, func(bool) error { return nil }, func(auto bool) error { calls = append(calls, auto); return fail })
	c := serve(t, r)

	var s store.Settings
	if err := call(t, c, "settings.get", nil, &s); err != nil || s.KeepRunning {
		t.Fatalf("default = %+v, %v; want keepRunning off", s, err)
	}
	if err := call(t, c, "settings.set", map[string]bool{"keepRunning": true}, &s); err != nil || !s.KeepRunning {
		t.Fatalf("set = %+v, %v", s, err)
	}
	// Unchanged: the start type is not touched again.
	if err := call(t, c, "settings.set", map[string]bool{"keepRunning": true, "connectOnStart": true}, &s); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || !calls[0] {
		t.Fatalf("start type calls = %v, want [true]", calls)
	}
	fail = errors.New("access denied")
	wantCode(t, call(t, c, "settings.set", map[string]bool{"keepRunning": false}, nil), ipc.CodeInternal)
	if got, _ := repo.Get(); !got.KeepRunning {
		t.Fatal("a failed start type change was saved")
	}
}

func TestIPCLogsExport(t *testing.T) {
	r := ipc.NewRouter()
	ipc.RegisterLogs(r, func() (string, error) { return "=== vpnsvc.log ===\nline\n", nil })
	var res ipc.LogsExportResult
	if err := call(t, serve(t, r), "logs.export", nil, &res); err != nil || res.Content != "=== vpnsvc.log ===\nline\n" {
		t.Fatalf("logs.export = %+v, %v", res, err)
	}
}

func TestNotificationPreferences(t *testing.T) {
	dir := t.TempDir()
	repo := &store.SettingsRepo{Store: store.New(dir)}
	router := ipc.NewRouter()
	unexpected := func(bool) error {
		t.Fatal("notification change touched Windows startup settings")
		return nil
	}
	ipc.RegisterSettings(router, repo, unexpected, unexpected)
	set := func(params string) ipc.Response {
		return router.Dispatch(t.Context(), []byte(`{"v":1,"id":"1","method":"settings.set","params":`+params+`}`))
	}
	assertSaved := func(want ...string) {
		t.Helper()
		restarted := &store.SettingsRepo{Store: store.New(dir)}
		s, err := restarted.Get()
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		var fields struct {
			Disabled []string `json:"disabledNotifications"`
		}
		if err := json.Unmarshal(data, &fields); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(fields.Disabled, want) || !s.MuteNotifications || s.Language != "ru" || s.UpdateCheck != "on" {
			t.Fatalf("after restart: %s, want disabled categories %v with other settings intact", data, want)
		}
	}

	// A pre-019 document keeps the global mute and has no category exclusions.
	if err := repo.Store.Save("settings", 1, map[string]any{
		"muteNotifications": true, "language": "ru", "updateCheck": "on",
	}); err != nil {
		t.Fatal(err)
	}
	assertSaved()
	if resp := set(`{"disabledNotifications":["connected","disconnected","error","failover","update"]}`); resp.Error != nil {
		t.Fatal(resp.Error)
	}
	assertSaved("connected", "disconnected", "error", "failover", "update")
	if resp := set(`{"disabledNotifications":["connected"]}`); resp.Error != nil {
		t.Fatal(resp.Error)
	}
	if resp := set(`{"connectOnStart":true}`); resp.Error != nil {
		t.Fatal(resp.Error)
	}
	for _, bad := range []string{`["unknown"]`, `["error","error"]`, `[""]`, `[1]`, `"update"`} {
		resp := set(`{"startWithWindows":true,"disabledNotifications":` + bad + `}`)
		if resp.Error == nil || resp.Error.Code != ipc.CodeBadRequest {
			t.Errorf("accepted invalid categories %s: %+v", bad, resp)
		}
	}
	assertSaved("connected")
	if resp := set(`{"disabledNotifications":[]}`); resp.Error != nil {
		t.Fatal(resp.Error)
	}
	assertSaved()
}
