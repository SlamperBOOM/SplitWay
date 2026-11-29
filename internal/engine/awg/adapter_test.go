package awg

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"customvpnclient/internal/engine"
	"customvpnclient/internal/profile"
)

type fakeEngine struct {
	mu     sync.Mutex
	calls  []string
	rx     atomic.Uint64
	tx     atomic.Uint64
	gone   atomic.Bool
	confOK atomic.Bool // config file present with the key while installing
}

func newFake(t *testing.T) (*Adapter, *fakeEngine, profile.Profile, engine.Secrets) {
	t.Helper()
	s, sec := sample(t)
	raw, _ := json.Marshal(s)
	f := &fakeEngine{}
	a := New("amneziawg.exe", t.TempDir(), engine.Lock{})
	a.Verify = func(string) error { return nil }
	a.Resolve = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("198.51.100.77")}, nil
	}
	a.Run = func(_ context.Context, _ string, args ...string) error {
		f.mu.Lock()
		f.calls = append(f.calls, strings.Join(args, " "))
		f.mu.Unlock()
		if args[0] == "/uninstalltunnelservice" {
			time.AfterFunc(100*time.Millisecond, func() { f.gone.Store(true) }) // removed asynchronously, like the real service
		}
		if args[0] == "/installtunnelservice" {
			b, _ := os.ReadFile(args[1])
			f.confOK.Store(strings.Contains(string(b), sec[profile.SecretPrivateKey]) && strings.Contains(string(b), "Table = off"))
		}
		return nil
	}
	a.Stats = func(alias string) (uint64, uint64, error) {
		if alias != TunnelName || f.gone.Load() {
			return 0, 0, errors.New("not found")
		}
		return f.rx.Load(), 10 + f.tx.Load(), nil
	}
	a.PollInterval = 20 * time.Millisecond
	a.StallAfter = 150 * time.Millisecond
	return a, f, profile.Profile{Protocol: profile.AmneziaWG, Settings: raw}, engine.Secrets(sec)
}

func waitEvent(t *testing.T, a *Adapter, pred func(engine.Event) bool) engine.Event {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case e := <-a.Events():
			if pred(e) {
				return e
			}
		case <-deadline:
			t.Fatal("expected event did not arrive")
		}
	}
}

func TestAdapterUpTrafficStop(t *testing.T) {
	a, f, p, sec := newFake(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	x, err := a.Prepare(ctx, p, sec)
	if err != nil {
		t.Fatal(err)
	}
	if x.Interface != TunnelName || x.HasIPv6 || x.DNS[0].String() != "1.1.1.1" || x.ServerIPs[0].String() != "198.51.100.77" {
		t.Fatalf("exit %+v", x)
	}
	// rx stays 0: an idle tunnel is up; the session's probe checks that the server answers
	if _, err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if !f.confOK.Load() {
		t.Fatal("tunnel installed without a complete config")
	}
	waitEvent(t, a, func(e engine.Event) bool { return e.Kind == engine.StateChanged && e.Up })
	f.rx.Store(5000)
	waitEvent(t, a, func(e engine.Event) bool { return e.Kind == engine.Traffic && e.BytesDown == 5000 })
	if err := a.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.Stop(ctx); err != nil {
		t.Fatal("second Stop:", err)
	}
	if _, err := os.Stat(a.confPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("config with the private key left after Stop")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls[0] != "/installtunnelservice "+a.confPath() || f.calls[len(f.calls)-1] != "/uninstalltunnelservice "+TunnelName {
		t.Fatalf("calls %v", f.calls)
	}
}

func TestAdapterNeverAppears(t *testing.T) {
	a, f, p, sec := newFake(t)
	if _, err := a.Prepare(context.Background(), p, sec); err != nil {
		t.Fatal(err)
	}
	f.gone.Store(true) // the tunnel service never creates its adapter
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := a.Start(ctx); engine.CodeOf(err) != engine.EngineStartFailed {
		t.Fatalf("err = %v, want ENGINE_START_FAILED", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if last := f.calls[len(f.calls)-1]; last != "/uninstalltunnelservice "+TunnelName {
		t.Fatalf("tunnel left installed after failed start: %v", f.calls)
	}
}

func TestAdapterDetectsDrop(t *testing.T) {
	for name, cause := range map[string]func(*fakeEngine){
		"adapter removed": func(f *fakeEngine) { f.gone.Store(true) },
		"server silent": func(f *fakeEngine) { // sending goes on, nothing comes back
			go func() {
				for range 100 {
					f.tx.Add(100)
					time.Sleep(10 * time.Millisecond)
				}
			}()
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, f, p, sec := newFake(t)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = a.Prepare(ctx, p, sec)
			f.rx.Store(1)
			if _, err := a.Start(ctx); err != nil {
				t.Fatal(err)
			}
			defer a.Stop(ctx) //nolint:errcheck
			cause(f)
			e := waitEvent(t, a, func(e engine.Event) bool { return e.Kind == engine.StateChanged && !e.Up })
			if e.Reason == "" {
				t.Fatal("drop without a reason")
			}
		})
	}
}

// Stop returns only after the adapter is gone, so an immediate reconnect never mistakes the dying
// adapter for the new one (lab 2026-11-29).
func TestStopWaitsForAdapterRemoval(t *testing.T) {
	a, f, p, sec := newFake(t)
	if _, err := a.Prepare(context.Background(), p, sec); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	_ = a.Stop(context.Background())
	if !f.gone.Load() {
		t.Fatal("Stop returned while the tunnel adapter still existed")
	}
}
