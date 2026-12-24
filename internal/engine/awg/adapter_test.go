//go:build windows

package awg

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"splitway/internal/engine"
	"splitway/internal/profile"
)

type fakeTunnel struct {
	mu      sync.Mutex
	upErr   error
	uapi    string
	addrs   []netip.Prefix
	ups     int
	mtu     int
	closes  int
	rx, tx  atomic.Uint64
	statErr atomic.Bool
	// adapterDown: the OS reports the adapter not operational
	adapterDown atomic.Bool
}

func (f *fakeTunnel) Up(_ context.Context, name string, mtu int, uapi string, addrs []netip.Prefix) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ups++
	f.mtu = mtu
	if name != TunnelName {
		return errors.New("wrong adapter name " + name)
	}
	f.uapi, f.addrs = uapi, addrs
	return f.upErr
}

func (f *fakeTunnel) Stats() (uint64, uint64, error) {
	if f.statErr.Load() {
		return 0, 0, errors.New("device closed")
	}
	return f.rx.Load(), f.tx.Load(), nil
}

func (f *fakeTunnel) Close() error {
	f.mu.Lock()
	f.closes++
	f.mu.Unlock()
	return nil
}

func newFake(t *testing.T) (*Adapter, *fakeTunnel, profile.Profile, engine.Secrets) {
	t.Helper()
	s, sec := sample(t)
	raw, _ := json.Marshal(s)
	f := &fakeTunnel{}
	a := New(filepath.Join(t.TempDir(), "wintun.dll"), engine.Lock{})
	a.Verify = func(string) error { return nil }
	a.Resolve = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("198.51.100.77")}, nil
	}
	a.NewTunnel = func() tunnel { return f }
	a.Gone = func(string) bool { return true }
	a.AdapterUp = func(string) bool { return !f.adapterDown.Load() }
	a.PollInterval = 20 * time.Millisecond
	a.StallAfter = 150 * time.Millisecond
	a.LinkMTU = func(netip.Addr) int { return 0 }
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
	if _, err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	uapi, addrs := f.uapi, f.addrs
	f.mu.Unlock()
	if !strings.Contains(uapi, "endpoint=198.51.100.77:41287\n") || !strings.Contains(uapi, "random_trailers=true") {
		t.Fatalf("device got an incomplete config:\n%s", uapi)
	}
	if len(addrs) != 1 || addrs[0].String() != "10.8.1.5/32" {
		t.Fatalf("addresses %v", addrs)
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
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closes != 1 {
		t.Fatalf("device closed %d times, want 1", f.closes)
	}
	// Keys go to the device in memory only (plan, Constitution VI).
	if ents, _ := os.ReadDir(a.WorkDir); len(ents) != 0 {
		t.Fatalf("files written to the work dir: %v", ents)
	}
}

func TestAdapterStartFails(t *testing.T) {
	a, f, p, sec := newFake(t)
	if _, err := a.Prepare(context.Background(), p, sec); err != nil {
		t.Fatal(err)
	}
	f.upErr = errors.New("create adapter Splitway-AmneziaWG: access denied")
	if _, err := a.Start(context.Background()); engine.CodeOf(err) != engine.EngineStartFailed {
		t.Fatalf("err = %v, want ENGINE_START_FAILED", err)
	}
	// Up closes what it opened itself; the adapter must not keep a half-open device either.
	if err := a.Stop(context.Background()); err != nil || f.closes != 0 {
		t.Fatalf("Stop after failed start: err %v, closes %d", err, f.closes)
	}
}

func TestAdapterWintunIntegrity(t *testing.T) {
	a, f, p, sec := newFake(t)
	a.Verify = func(string) error { return engine.ErrIntegrity }
	if _, err := a.Prepare(context.Background(), p, sec); engine.CodeOf(err) != engine.EngineStartFailed {
		t.Fatalf("Prepare with a tampered wintun.dll: %v", err)
	}
	if f.ups != 0 {
		t.Fatal("device started with an unverified wintun.dll")
	}
}

func TestAdapterDetectsDrop(t *testing.T) {
	for name, cause := range map[string]func(*fakeTunnel){
		"device gone": func(f *fakeTunnel) { f.statErr.Store(true) },
		// Disabling the Wintun adapter leaves the device running and silent (002 lab 2026-12-02).
		"adapter disabled": func(f *fakeTunnel) { f.adapterDown.Store(true) },
		"server silent": func(f *fakeTunnel) { // sending goes on (handshake retries), nothing comes back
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
			defer a.Stop(ctx)                                                              //nolint:errcheck
			waitEvent(t, a, func(e engine.Event) bool { return e.Kind == engine.Traffic }) // one healthy poll first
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
	a, _, p, sec := newFake(t)
	var gone atomic.Bool
	a.Gone = func(string) bool { return gone.Load() }
	if _, err := a.Prepare(context.Background(), p, sec); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(100*time.Millisecond, func() { gone.Store(true) })
	_ = a.Stop(context.Background())
	if !gone.Load() {
		t.Fatal("Stop returned while the tunnel adapter still existed")
	}
}

// A dual-stack server name must not pin the tunnel to IPv6 on an IPv4-only network.
func TestPrepareEndpointPrefersIPv4(t *testing.T) {
	a, f, p, sec := newFake(t)
	a.Resolve = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("2001:db8::77"), netip.MustParseAddr("198.51.100.77")}, nil
	}
	if _, err := a.Prepare(context.Background(), p, sec); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer a.Stop(context.Background()) //nolint:errcheck
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.Contains(f.uapi, "endpoint=198.51.100.77:41287\n") {
		t.Fatalf("endpoint is not the IPv4 address:\n%s", f.uapi)
	}
}

// 003 US7: without an MTU line the tunnel MTU follows the link to the server; a profile MTU wins.
func TestAdapterMTUFromLink(t *testing.T) {
	for _, c := range []struct {
		profileMTU, link, want int
	}{
		{0, 1492, 1420}, // IPv4 endpoint: 1492-60 is above 1420
		{0, 1400, 1340},
		{0, 0, 1420},
		{1380, 1300, 1380},
	} {
		a, f, p, sec := newFake(t)
		var s profile.AWGSettings
		_ = json.Unmarshal(p.Settings, &s)
		s.MTU = c.profileMTU
		p.Settings, _ = json.Marshal(s)
		var asked netip.Addr
		a.LinkMTU = func(dst netip.Addr) int { asked = dst; return c.link }
		if _, err := a.Prepare(context.Background(), p, sec); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		got := f.mtu
		f.mu.Unlock()
		_ = a.Stop(context.Background())
		if got != c.want {
			t.Errorf("%+v: mtu %d", c, got)
		}
		if c.profileMTU == 0 && asked.String() != "198.51.100.77" {
			t.Errorf("link MTU asked for %v, want the endpoint", asked)
		}
	}
}

// 004 FR-007: the tunnel's own subnets come from [Interface] Address, masked.
func TestPrepareSubnets(t *testing.T) {
	a, _, p, sec := newFake(t)
	var s profile.AWGSettings
	if err := json.Unmarshal(p.Settings, &s); err != nil {
		t.Fatal(err)
	}
	s.Address = []netip.Prefix{netip.MustParsePrefix("10.8.0.2/24"), netip.MustParsePrefix("fd00:8::2/64")}
	p.Settings, _ = json.Marshal(s)
	x, err := a.Prepare(context.Background(), p, sec)
	if err != nil {
		t.Fatal(err)
	}
	if len(x.Subnets) != 2 || x.Subnets[0].String() != "10.8.0.0/24" || x.Subnets[1].String() != "fd00:8::/64" {
		t.Fatalf("subnets %v", x.Subnets)
	}
}
