package contract

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"customvpnclient/internal/ipc"
	"customvpnclient/internal/store"
)

func serve(t *testing.T, r *ipc.Router) *ipc.Client {
	t.Helper()
	name := fmt.Sprintf(`\\.\pipe\CustomVPNClient-contract-%s-%d`, t.Name(), time.Now().UnixNano())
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
	ipc.RegisterSettings(r, repo, func(on bool) error { calls = append(calls, on); return fail })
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

func TestIPCLogsExport(t *testing.T) {
	r := ipc.NewRouter()
	ipc.RegisterLogs(r, func() (string, error) { return "=== vpnsvc.log ===\nline\n", nil })
	var res ipc.LogsExportResult
	if err := call(t, serve(t, r), "logs.export", nil, &res); err != nil || res.Content != "=== vpnsvc.log ===\nline\n" {
		t.Fatalf("logs.export = %+v, %v", res, err)
	}
}
