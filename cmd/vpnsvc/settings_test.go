package main

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"customvpnclient/internal/session"
	"customvpnclient/internal/store"
)

func TestConnectOnStart(t *testing.T) {
	repo := &store.SettingsRepo{Store: store.New(t.TempDir())}
	var got []string
	connect := func(id string) error { got = append(got, id); return nil }
	set := func(on bool, last string) {
		if _, err := repo.Update(func(s *store.Settings) error { s.ConnectOnStart, s.LastProfileID = on, last; return nil }); err != nil {
			t.Fatal(err)
		}
	}

	if id, err := connectOnStart(repo, connect); id != "" || err != nil {
		t.Fatalf("defaults: id=%q err=%v", id, err)
	}
	set(false, "p1")
	if id, _ := connectOnStart(repo, connect); id != "" {
		t.Fatal("setting off must not connect")
	}
	set(true, "")
	if id, _ := connectOnStart(repo, connect); id != "" {
		t.Fatal("no last profile must not connect")
	}
	set(true, "p1")
	if id, err := connectOnStart(repo, connect); id != "p1" || err != nil || len(got) != 1 || got[0] != "p1" {
		t.Fatalf("id=%q err=%v connects=%v", id, err, got)
	}
}

// fakeSession fails the first `fails` connects, then connects.
type fakeSession struct {
	mu       sync.Mutex
	st       session.Status
	fails    int
	connects int
}

func (f *fakeSession) status() session.Status { f.mu.Lock(); defer f.mu.Unlock(); return f.st }
func (f *fakeSession) set(s session.Status)   { f.mu.Lock(); defer f.mu.Unlock(); f.st = s }
func (f *fakeSession) connect(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.connects++
	if f.connects <= f.fails {
		f.st = session.Status{State: session.Disconnected, ProfileID: id, LastError: &session.ErrorInfo{Code: "ENGINE_START_FAILED"}}
	} else {
		f.st = session.Status{State: session.Connected, ProfileID: id}
	}
	return nil
}

func TestStartRetry(t *testing.T) {
	retry := func(f *fakeSession) startRetry {
		return startRetry{status: f.status, connect: f.connect, tries: 3, pause: time.Millisecond, poll: time.Millisecond, log: slog.New(slog.DiscardHandler)}
	}
	for _, c := range []struct {
		name        string
		fails, want int
	}{
		{"connected at once", 0, 1},
		{"connects on the second try", 1, 2},
		{"gives up after three tries", 5, 3},
	} {
		f := &fakeSession{fails: c.fails}
		_ = f.connect("p1")
		retry(f).run(context.Background(), "p1")
		if f.connects != c.want {
			t.Errorf("%s: %d connects, want %d", c.name, f.connects, c.want)
		}
	}

	// The user disconnected (no error) or picked another profile: no retry.
	for _, s := range []session.Status{
		{State: session.Disconnected, ProfileID: "p1"},
		{State: session.Disconnected, ProfileID: "p2", LastError: &session.ErrorInfo{Code: "X"}},
	} {
		f := &fakeSession{}
		f.set(s)
		retry(f).run(context.Background(), "p1")
		if f.connects != 0 {
			t.Errorf("%+v: retried", s)
		}
	}
}
