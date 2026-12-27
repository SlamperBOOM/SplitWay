package session

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"splitway/internal/engine"
	"splitway/internal/policy"
	"splitway/internal/profile"
	"splitway/internal/rules"
)

func (e *env) failovers() []FailoverEvent {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []FailoverEvent
	for _, ev := range e.events {
		if f, ok := ev.(FailoverEvent); ok {
			out = append(out, f)
		}
	}
	return out
}

func (e *env) warnings(code string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, ev := range e.events {
		if w, ok := ev.(ErrorInfo); ok && w.Code == code {
			n++
		}
	}
	return n
}

func (e *env) waitAttempt(t *testing.T, n int) {
	t.Helper()
	for deadline := time.Now().Add(6 * time.Second); e.m.Status().Attempt < n; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("attempt %d not reached: %+v history %s", n, e.m.Status(), e.history())
		}
	}
}

// dropAndFail connects p, then makes every later attempt of p fail and drops the session.
func (e *env) dropAndFail(t *testing.T, ids ...string) {
	t.Helper()
	_ = e.m.Connect("p")
	e.waitState(t, Connected)
	for _, id := range ids {
		e.setMode(id, "down")
	}
	e.dp.Stop()
}

// Without a backup the v1 retries go on with the same profile (FR-023 of 001).
func TestNoBackupKeepsRetrying(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok", "b": "start-ok"}, true)
	e.dropAndFail(t, "p")
	e.waitAttempt(t, 5)
	if s := e.m.Status(); s.ProfileID != "p" || s.State != Reconnecting {
		t.Fatalf("status %+v", s)
	}
	if len(e.failovers()) != 0 {
		t.Fatal("failover without a backup")
	}
}

// With a backup, the third failed attempt in a row switches to it; the kill switch stays on.
func TestFailoverToBackup(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok", "b": "start-ok"}, true)
	e.backups = map[string]string{"p": "b"}
	e.dropAndFail(t, "p")
	for deadline := time.Now().Add(6 * time.Second); e.m.Status().ProfileID != "b" || e.m.Status().State != Connected; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no failover: %+v history %s", e.m.Status(), e.history())
		}
	}
	if fs := e.failovers(); len(fs) != 1 || fs[0] != (FailoverEvent{From: "p", To: "b"}) {
		t.Fatalf("failover events %+v", fs)
	}
	if g := e.guard.snapshot(); g.current == nil || g.removes != 0 {
		t.Fatalf("kill switch lost during failover: %+v", g)
	}
	e.mu.Lock()
	engines := len(e.adapters)
	e.mu.Unlock()
	// 1 first connect + 3 failed attempts of p + 1 connect of b
	if engines != 5 {
		t.Fatalf("engine starts %d, want 5: the switch must come after exactly 3 failed attempts", engines)
	}
}

// A cycle p -> b -> p switches once, then keeps retrying b with the growing back-off.
func TestFailoverCycleStops(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok", "b": "start-ok"}, true)
	e.backups = map[string]string{"p": "b", "b": "p"}
	e.dropAndFail(t, "p", "b")
	e.waitAttempt(t, 10)
	if s := e.m.Status(); s.ProfileID != "b" || s.State != Reconnecting {
		t.Fatalf("status %+v", s)
	}
	if fs := e.failovers(); len(fs) != 1 {
		t.Fatalf("failover events %+v, want one", fs)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := 1; i < len(e.pauses); i++ {
		if e.pauses[i] < e.pauses[i-1] {
			t.Fatalf("back-off went down after the switch: %v", e.pauses)
		}
	}
}

// A backup that no longer exists is ignored and reported once.
func TestFailoverMissingBackup(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok"}, true)
	e.backups = map[string]string{"p": "gone"}
	e.dropAndFail(t, "p")
	e.waitAttempt(t, 7)
	if s := e.m.Status(); s.ProfileID != "p" {
		t.Fatalf("status %+v", s)
	}
	if len(e.failovers()) != 0 {
		t.Fatal("failover to a missing profile")
	}
	if n := e.warnings(CodeFailoverMissing); n != 1 {
		t.Fatalf("%d warnings about the missing backup, want 1", n)
	}
}

// A successful connect starts a new outage: the backup's own backup is tried again later.
func TestFailoverResetsAfterConnect(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok", "b": "start-ok"}, true)
	e.backups = map[string]string{"p": "b", "b": "p"}
	e.dropAndFail(t, "p")
	for deadline := time.Now().Add(6 * time.Second); e.m.Status().ProfileID != "b" || e.m.Status().State != Connected; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no failover: %+v", e.m.Status())
		}
	}
	e.setMode("p", "start-ok")
	e.setMode("b", "down")
	e.dp.Stop()
	for deadline := time.Now().Add(6 * time.Second); e.m.Status().ProfileID != "p" || e.m.Status().State != Connected; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no failover back: %+v history %s", e.m.Status(), e.history())
		}
	}
}

type proxyAdapter struct{ engine.Adapter }

func (a proxyAdapter) Start(ctx context.Context) (engine.Exit, error) {
	x, err := a.Adapter.Start(ctx)
	x.Interface = ""
	x.Outbound = []byte(`{"tag":"vpn","type":"direct"}`)
	return x, err
}

func TestProxyHealthThresholdAndFailover(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok", "spare": "start-ok"}, true)
	e.backups = map[string]string{"p": "spare"}
	factory := e.m.d.Engine
	e.m.d.Engine = func(p profile.Profile) (Engine, error) {
		eng, err := factory(p)
		if p.ID == "p" {
			eng.Adapter = proxyAdapter{eng.Adapter}
		}
		return eng, err
	}
	var calls atomic.Int32
	e.m.d.HealthEvery = 20 * time.Millisecond
	e.m.d.CheckProxy = func(context.Context, engine.Exit) error {
		n := calls.Add(1)
		if n == 3 {
			return nil
		} // two failures then success reset the streak
		return errors.New("unavailable")
	}
	e.m.d.Verify = func(_ context.Context, x engine.Exit) error {
		if len(x.Outbound) != 0 && calls.Load() > 0 {
			return errors.New("still down")
		}
		return nil
	}
	if err := e.m.Connect("p"); err != nil {
		t.Fatal(err)
	}
	e.waitHistory(t, "Connected,Reconnecting")
	if calls.Load() != 6 {
		t.Fatalf("drop after %d probes", calls.Load())
	}
	e.waitHistory(t, "Reconnecting,Connected")
	if e.m.Status().ProfileID != "spare" || len(e.failovers()) != 1 {
		t.Fatal("outage did not fail over")
	}
}

// The first request (or the original connection) does not count as a retry.
// After the third failure the backup must not wait for the primary's back-off.
func TestFailoverOnOutage(t *testing.T) {
	for _, scenario := range []string{"start", "probe", "drop"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t, map[string]string{"p": "start-ok", "b": "start-ok"}, true)
				e.backups = map[string]string{"p": "b"}
				e.m.d.Pause = reconnectPause
				if scenario == "start" {
					e.setMode("p", "down")
				}
				verified := make(chan struct{})
				e.m.d.Verify = func(ctx context.Context, _ engine.Exit) error {
					s := e.m.Status()
					if s.ProfileID == "p" {
						if scenario == "drop" && s.State == Connecting {
							return nil
						}
						return errors.New("no answer")
					}
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-verified:
						return nil
					}
				}
				if err := e.m.Connect("p"); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				if scenario == "drop" {
					if e.m.Status().State != Connected {
						t.Fatal("primary never connected")
					}
					e.adapters[0].drop()
					synctest.Wait()
				}
				for i, pause := range []time.Duration{time.Second, 2 * time.Second} {
					s := e.m.Status()
					if s.State != Reconnecting || s.Attempt != i+1 || s.ProfileID != "p" ||
						len(e.adapters) != i+2 || len(e.failovers()) != 0 || s.LastError == nil {
						t.Fatalf("retry %d: %+v, starts %d, events %v", i+1, s, len(e.adapters), e.failovers())
					}
					if e.guard.snapshot().current == nil || e.routes.Count() != 0 {
						t.Fatal("unprotected retry or residual route")
					}
					time.Sleep(pause)
					synctest.Wait()
				}
				if s := e.m.Status(); s.State != Reconnecting || s.ProfileID != "b" || s.LastError != nil || len(e.adapters) != 5 {
					t.Fatalf("backup must be verifying after three retries: %+v, starts %d", s, len(e.adapters))
				}
				if fs := e.failovers(); len(fs) != 1 || fs[0] != (FailoverEvent{From: "p", To: "b"}) {
					t.Fatalf("failover events %+v", fs)
				}
				close(verified)
				synctest.Wait()
				if s := e.m.Status(); s.State != Connected || s.ProfileID != "b" || s.Attempt != 0 || e.guard.snapshot().removes != 0 {
					t.Fatalf("backup status %+v, protection %+v", s, e.guard.snapshot())
				}
			})
		})
	}
}

func TestPendingFailover(t *testing.T) {
	for _, action := range []string{"disconnect", "switch", "recover", "delete", "disable"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t, map[string]string{"p": "down", "b": "start-ok", "q": "start-ok"}, true)
				e.backups = map[string]string{"p": "b"}
				e.m.d.Pause = reconnectPause
				_ = e.m.Connect("p")
				time.Sleep(time.Second)
				synctest.Wait()
				if s := e.m.Status(); s.State != Reconnecting || s.Attempt != 2 {
					t.Fatalf("before %s: %+v", action, s)
				}
				switch action {
				case "disconnect":
					_ = e.m.Disconnect()
					e.clean(t)
				case "switch":
					_ = e.m.Connect("q")
				case "recover":
					e.setMode("p", "start-ok")
				case "delete", "disable":
					e.mu.Lock()
					delete(e.backups, "p")
					if action == "delete" {
						delete(e.modes, "b") // deleting b also clears its references
					}
					e.mu.Unlock()
				}
				time.Sleep(15 * time.Second)
				synctest.Wait()
				s := e.m.Status()
				if action == "recover" {
					if s.ProfileID != "p" || s.State != Connected || s.Attempt != 0 {
						t.Fatalf("primary did not recover: %+v", s)
					}
					e.setMode("p", "down")
					e.dp.Stop()
					time.Sleep(time.Second)
					synctest.Wait()
					if s := e.m.Status(); s.Attempt != 2 || s.ProfileID != "p" {
						t.Fatalf("failure count not reset: %+v", s)
					}
				}
				if warnings := e.warnings(CodeFailoverMissing); action == "delete" && warnings != 1 || action != "delete" && warnings != 0 {
					t.Fatalf("after %s: %d missing profile warnings", action, warnings)
				}
				if action == "switch" && (s.ProfileID != "q" || s.State != Connected) ||
					action == "disconnect" && s.State != Disconnected || len(e.failovers()) != 0 {
					t.Fatalf("after %s: %+v, events %v", action, s, e.failovers())
				}
			})
		})
	}
}

func TestInitialFailureWithBackupStopsOnPermanentError(t *testing.T) {
	for _, mode := range []string{"fail-auth", "start-ok", "down"} {
		e := newEnv(t, map[string]string{"p": mode, "b": "start-ok"}, true)
		e.backups = map[string]string{"p": "b"}
		e.guard.applyErr = errors.New("filters unavailable")
		_ = e.m.Connect("p")
		e.waitHistory(t, "Connecting,Failed,Disconnected")
		if len(e.failovers()) != 0 {
			t.Fatal("cannot switch after a permanent failure")
		}
		e.clean(t)
	}
}

// The primary blocks leaks. The backup has its own engine and disables the
// kill switch, so it must only release protection after successful verification.
func TestFailoverProtectionChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, map[string]string{"p": "hang", "b": "start-ok"}, true)
		e.backups = map[string]string{"p": "b"}
		profiles := e.m.d.Profiles
		e.m.d.Profiles = func(id string) (profile.Profile, error) {
			p, err := profiles(id)
			p.KillSwitch = id == "p"
			return p, err
		}
		e.m.d.VerifyExit = func(context.Context, engine.Exit) error {
			return errors.New("early exit probe blocked by primary kill switch")
		}
		e.m.d.Verify = func(context.Context, engine.Exit) error {
			if g := e.guard.snapshot(); g.current == nil || g.current.Transition || g.removes != 0 {
				t.Errorf("unprotected or blocked tunnel probe: %+v", g)
			}
			return nil
		}
		_ = e.m.Connect("p")
		// Four handshake timeouts of two seconds each and two 50ms pauses.
		time.Sleep(9 * time.Second)
		synctest.Wait()
		if s := e.m.Status(); s.State != Connected || s.ProfileID != "b" || e.guard.snapshot().removes != 1 {
			t.Fatalf("status %+v, guard %+v", s, e.guard.snapshot())
		}
	})
}

type unresolvedAdapter struct {
	engine.Adapter
	t *testing.T
}

func (a unresolvedAdapter) Prepare(context.Context, profile.Profile, engine.Secrets) (engine.Exit, error) {
	return engine.Exit{}, engine.Errorf(engine.ServerUnreachable, "name lookup failed")
}

func (a unresolvedAdapter) Release(ctx context.Context) error {
	if d, ok := ctx.Deadline(); !ok || time.Until(d) > 5*time.Second {
		a.t.Error("release can consume the whole failover window")
	}
	time.Sleep(time.Second)
	return nil
}

func TestFailoverPrepareAndRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, map[string]string{"p": "down", "b": "start-ok"}, true)
		e.backups = map[string]string{"p": "b"}
		e.m.d.ConnectTimeout = 30 * time.Second
		factory := e.m.d.Engine
		e.m.d.Engine = func(p profile.Profile) (Engine, error) {
			eng, err := factory(p)
			if p.ID == "p" {
				eng.Adapter = unresolvedAdapter{eng.Adapter, t}
			}
			return eng, err
		}
		e.m.d.Verify = func(ctx context.Context, _ engine.Exit) error {
			if d, ok := ctx.Deadline(); !ok || time.Until(d) > 14*time.Second {
				t.Error("release time not included in the 15 second window")
			}
			return nil
		}
		_ = e.m.Connect("p")
		synctest.Wait()
		if g := e.guard.snapshot(); g.current == nil || !g.current.Transition || e.dp.isRunning() {
			t.Fatalf("no protection before the first handshake: %+v", g)
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if s := e.m.Status(); s.State != Connected || s.ProfileID != "b" {
			t.Fatalf("status %+v", s)
		}
	})
}

func TestFailoverDeadPlaneKeepsProtection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newPolicyEnv(t)
		e.setMode("p1", "down")
		e.setMode("b", "start-ok")
		e.backups = map[string]string{"p1": "b"}
		profiles := e.m.d.Profiles
		e.m.d.Profiles = func(id string) (profile.Profile, error) {
			p, err := profiles(id)
			p.KillSwitch = id != "b"
			return p, err
		}
		e.list.Rules = []rules.Rule{{Kind: rules.Domain, Value: "test.example"}}
		e.m.d.Resolver = &policy.Resolver{Lookup: func(context.Context, string) ([]netip.Addr, error) {
			e.dp.Stop() // between verification and the final liveness check
			return nil, errors.New("tunnel gone")
		}}
		_ = e.m.Connect("p1")
		time.Sleep(110 * time.Millisecond)
		synctest.Wait()
		s := e.m.Status()
		if g := e.guard.snapshot(); s.ProfileID != "b" || s.State != Reconnecting || g.current == nil || g.removes != 0 {
			t.Fatalf("dead tunnel: status %+v, guard %+v", s, g)
		}
	})
}

// Check both the plan installed in the data plane and the guard that
// removes mandatory VPN destinations from the physical LAN exceptions.
func TestFailoverSplitPolicy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newPolicyEnv(t)
		e.setMode("b", "start-ok")
		e.backups = map[string]string{"p1": "b"}
		e.pol.Mode = rules.Whitelist
		tunnel := netip.MustParseAddr("10.77.0.1")
		direct := netip.MustParseAddr("10.77.0.2")
		e.list.Rules = []rules.Rule{{Kind: rules.IP, Value: tunnel.String()}}
		var checked []string
		e.m.d.VerifyRoutes = func(_ context.Context, _ engine.Exit, plan policy.Plan) error {
			for _, p := range []policy.Plan{plan, e.dp.applied()} {
				if p.Mode != rules.Whitelist || len(p.Prefixes) != 1 || !p.Prefixes[0].Contains(tunnel) || p.Prefixes[0].Contains(direct) {
					t.Errorf("incorrect split plan: %+v", p)
				}
			}
			if g := e.guard.snapshot(); !g.protects(tunnel) || g.protects(direct) || g.current.Transition || g.removes != 0 {
				t.Errorf("incorrect split protection: %+v", g)
			}
			checked = append(checked, e.m.Status().ProfileID)
			return nil
		}
		_ = e.m.Connect("p1")
		synctest.Wait()
		e.setMode("p1", "down")
		e.adapters[0].drop()
		time.Sleep(time.Second)
		synctest.Wait()
		if s := e.m.Status(); s.State != Connected || s.ProfileID != "b" || !slices.Equal(checked, []string{"p1", "b"}) {
			t.Fatalf("status %+v, verified profiles %v", s, checked)
		}
	})
}

// Resolve the configured backup while system DNS is still available. A
// stalled lookup for the primary must not exhaust the probe budget first.
func TestFailoverBackupNameBeforeProtection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, map[string]string{"p": "down", "b": "start-ok"}, true)
		e.backups = map[string]string{"p": "b"}
		e.m.d.AllProfiles = func() ([]profile.Profile, error) {
			return []profile.Profile{awgProfile("p", "slow.example"), awgProfile("b", "vpn.example.com")}, nil
		}
		e.m.d.Ping = (&fakePinger{}).ping
		e.m.d.ResolveServer = func(ctx context.Context, host string) ([]netip.Addr, error) {
			if host == "slow.example" {
				<-ctx.Done()
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return resolveFake(ctx, host)
		}
		if err := e.m.Connect("p"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2*time.Second + time.Millisecond)
		synctest.Wait()
		g := e.guard.snapshot().current
		if g == nil || !slices.Contains(g.ProbeTargets, netip.MustParseAddr("198.51.100.20")) {
			t.Fatal("backup name was not resolved before the kill switch blocked system DNS")
		}
	})
}
