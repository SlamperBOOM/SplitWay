package session

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"splitway/internal/engine"
	"splitway/internal/policy"
	"splitway/internal/profile"
	"splitway/internal/rules"
)

type env struct {
	m        *Manager
	guard    fakeGuard
	routes   *fakeRoutes
	dp       *dataPlane
	adapters []*fakeAdapter
	verify   error
	modes    map[string]string
	backups  map[string]string // profile id -> failover profile id
	events   []any             // published events other than session.state and session.traffic
	pauses   []int             // attempts the manager waited after
	release  bool              // engines implement engine.Releaser (003 US13)
	released []string          // profile ids whose engine was released, in order
	flushes  []bool            // per DNS cache flush: whether the data plane was still running
	mu       sync.Mutex
	states   []string
	codes    []string
}

func newEnv(t *testing.T, modes map[string]string, killSwitch bool) *env {
	t.Helper()
	e := &env{routes: &fakeRoutes{}, dp: &dataPlane{}, modes: modes}
	e.m = NewManager(Deps{
		Profiles: func(id string) (profile.Profile, error) {
			e.mu.Lock()
			mode, ok := e.modes[id]
			e.mu.Unlock()
			if !ok {
				return profile.Profile{}, profile.ErrNotFound
			}
			s, _ := json.Marshal(mode)
			e.mu.Lock()
			backup := e.backups[id]
			e.mu.Unlock()
			return profile.Profile{ID: id, Name: id, Settings: s, PolicyID: "pol", KillSwitch: killSwitch, FailoverProfileID: backup}, nil
		},
		Secrets:  func(string) (map[string]string, error) { return nil, nil },
		Policies: func(string) (policy.Policy, bool, error) { return policy.None, true, nil },
		Engine: func(p profile.Profile) (Engine, error) {
			a := &fakeAdapter{events: make(chan engine.Event, 3)}
			e.mu.Lock()
			e.adapters = append(e.adapters, a)
			rel := e.release
			e.mu.Unlock()
			if rel {
				return Engine{Adapter: releasing{a, e, p.ID}, Protect: e.guard.apply}, nil
			}
			return Engine{Adapter: a, Protect: e.guard.apply}, nil
		},
		DataPlane: e.dp,
		FlushDNS: func() error {
			running := e.dp.isRunning()
			e.mu.Lock()
			e.flushes = append(e.flushes, running)
			e.mu.Unlock()
			return nil
		},
		RemoveProtection: e.guard.remove,
		Routes:           e.routes,
		Verify: func(context.Context, engine.Exit) error {
			e.mu.Lock()
			defer e.mu.Unlock()
			return e.verify
		},
		Publish: func(event string, data any) {
			if event == "session.traffic" {
				return
			}
			if event != "session.state" {
				e.mu.Lock()
				e.events = append(e.events, data)
				e.mu.Unlock()
				return
			}
			ev := data.(StateEvent)
			e.mu.Lock()
			e.states = append(e.states, string(ev.State))
			if ev.Error != nil {
				e.codes = append(e.codes, ev.Error.Code)
			}
			e.mu.Unlock()
		},
		ConnectTimeout: 2 * time.Second,
		Pause: func(attempt int) time.Duration {
			e.mu.Lock()
			e.pauses = append(e.pauses, attempt)
			e.mu.Unlock()
			return 50 * time.Millisecond
		},
	})
	t.Cleanup(func() { _ = e.m.Disconnect() })
	return e
}

func (e *env) waitState(t *testing.T, want State) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if e.m.Status().State == want {
			return
		}
	}
	t.Fatalf("state %s, want %s (history %v)", e.m.Status().State, want, e.history())
}

// setMode changes the fake engine mode the next connect attempt of profile id uses.
func (e *env) setMode(id, mode string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.modes[id] = mode
}

// waitHistory waits until the published states end with suffix.
func (e *env) waitHistory(t *testing.T, suffix string) {
	t.Helper()
	for deadline := time.Now().Add(6 * time.Second); !strings.HasSuffix(e.history(), suffix); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("history %s, want suffix %s", e.history(), suffix)
		}
	}
}

func (e *env) history() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return strings.Join(e.states, ",")
}

// clean asserts that nothing of a session is left: no filters, routes, data plane, engine.
func (e *env) clean(t *testing.T) {
	t.Helper()
	if e.guard.snapshot().current != nil {
		t.Error("filters left")
	}
	if e.routes.Count() != 0 {
		t.Error("exit route left")
	}
	if e.dp.isRunning() {
		t.Error("data plane left running")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, a := range e.adapters {
		if a.running.Load() {
			t.Error("engine left running")
		}
	}
}

func TestConnectDisconnect(t *testing.T) {
	e := newEnv(t, map[string]string{"p1": "start-ok"}, true)
	if err := e.m.Connect("p1"); err != nil {
		t.Fatal(err)
	}
	e.waitState(t, Connected)
	if e.guard.snapshot().current == nil {
		t.Error("kill switch on but no filters")
	}
	if ipv6, ok := e.routes.active["fake0"]; !ok || ipv6 || e.routes.Count() != 1 {
		t.Errorf("exit route: %v", e.routes.active)
	}
	if x := e.dp.cfg().Exit; x.Interface != "fake0" {
		t.Errorf("data plane config does not use the exit: %+v", x)
	}
	for deadline := time.Now().Add(2 * time.Second); e.m.Status().BytesDown == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no engine traffic")
		}
	}
	if s := e.m.Status(); s.BytesDown != 200 || s.BytesUp != 100 || s.ProfileID != "p1" {
		t.Errorf("status %+v", s)
	}
	if err := e.m.Disconnect(); err != nil {
		t.Fatal(err)
	}
	e.waitState(t, Disconnected)
	e.clean(t)
	if h := e.history(); h != "Connecting,Connected,Disconnected" {
		t.Errorf("history %s", h)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.flushes) != 1 || e.flushes[0] {
		t.Errorf("DNS cache flushes (true: data plane still running): %v, want one after the stop", e.flushes)
	}
}

func TestConnectFailures(t *testing.T) {
	for _, tc := range []struct {
		name, mode, code string
		verify, apply    error
	}{
		{"auth failed", "fail-auth", "AUTH_FAILED", nil, nil},
		{"server unreachable", "hang", "SERVER_UNREACHABLE", nil, nil},
		{"verify failed", "start-ok", "VERIFY_FAILED", errors.New("probe: no answer"), nil},
		{"filters failed", "start-ok", "POLICY_APPLY_FAILED", nil, errors.New("access denied")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, map[string]string{"p": tc.mode}, true)
			e.verify = tc.verify
			e.guard.applyErr = tc.apply
			if err := e.m.Connect("p"); err != nil {
				t.Fatal(err)
			}
			e.waitHistory(t, "Disconnected")
			// FR-017: Connected is never reported when the exit, the filters, or the probe fails.
			if h := e.history(); h != "Connecting,Failed,Disconnected" {
				t.Fatalf("history %s", h)
			}
			if s := e.m.Status(); s.LastError == nil || s.LastError.Code != tc.code {
				t.Fatalf("lastError %+v, want %s", s.LastError, tc.code)
			}
			e.clean(t)
		})
	}
}

// Fail verification with the full network stack up. Even a failed route
// removal must leave protection in place until rollback is confirmed.
func TestRouteVerificationRollback(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		failures   int
	}{
		{"removed", CodeVerifyFailed, 0},
		{"removed on retry", CodeVerifyFailed, 1},
		{"still present", CodePolicyApplyFailed, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, map[string]string{"p": "start-ok"}, true)
			var steps []string
			check := func(step string, running bool) {
				steps = append(steps, step)
				guarded := e.guard.snapshot().current != nil
				if e.m.Status().State != Connecting || !guarded || e.routes.Count() != 1 || e.dp.isRunning() != running {
					t.Errorf("unexpected network state during %s", step)
				}
			}
			e.m.d.Verify = func(context.Context, engine.Exit) error {
				check("probe", true)
				return nil
			}
			e.m.d.VerifyRoutes = func(context.Context, engine.Exit, policy.Plan) error {
				check("routes", true)
				return errors.New("protected route outside tunnel")
			}
			e.m.d.FlushDNS = func() error {
				check("flush", false)
				return nil
			}
			remaining := tc.failures
			e.m.d.Routes = rollbackRoutes{e.routes, func(name string) error {
				check("remove", false)
				if remaining > 0 {
					remaining--
					return errors.New("route busy")
				}
				return e.routes.RemoveExitRoute(name)
			}}
			if err := e.m.Connect("p"); err != nil {
				t.Fatal(err)
			}
			e.waitHistory(t, "Disconnected")
			want := "probe,routes,flush,remove"
			if tc.failures > 0 {
				want += ",remove"
			}
			if got := strings.Join(steps, ","); got != want {
				t.Errorf("steps %s, want %s", got, want)
			}
			if h := e.history(); h != "Connecting,Failed,Disconnected" {
				t.Errorf("history %s", h)
			}
			if s := e.m.Status(); s.LastError == nil || s.LastError.Code != tc.code {
				t.Errorf("last error %+v, want %s", s.LastError, tc.code)
			}
			if tc.failures == 2 {
				if g := e.guard.snapshot(); g.current == nil || g.removes != 0 || e.routes.Count() != 1 {
					t.Error("residual route left unguarded")
				}
			} else {
				e.clean(t)
			}
		})
	}
}

type rollbackRoutes struct {
	*fakeRoutes
	remove func(string) error
}

func (r rollbackRoutes) RemoveExitRoute(name string) error { return r.remove(name) }

func TestSecondConnectReplacesFirst(t *testing.T) {
	e := newEnv(t, map[string]string{"a": "start-ok", "b": "start-ok"}, true)
	_ = e.m.Connect("a")
	e.waitState(t, Connected)
	if err := e.m.Connect("b"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); e.m.Status().ProfileID != "b" || e.m.Status().State != Connected; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("status %+v history %s", e.m.Status(), e.history())
		}
	}
	// The status changes just before the event is published: wait for the event too.
	e.waitHistory(t, "Connecting,Connected,Disconnected,Connecting,Connected")
	if h := e.history(); h != "Connecting,Connected,Disconnected,Connecting,Connected" {
		t.Errorf("history %s", h)
	}
	if e.adapters[0].running.Load() {
		t.Error("first engine still running (FR-022)")
	}
}

func TestKillSwitchOffInstallsNoFilters(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok"}, false)
	_ = e.m.Connect("p")
	e.waitState(t, Connected)
	if e.guard.snapshot().applies != 0 {
		t.Error("filters applied with kill switch off")
	}
}

func TestConnectUnknownProfile(t *testing.T) {
	e := newEnv(t, map[string]string{}, true)
	if err := e.m.Connect("nope"); !errors.Is(err, profile.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if e.m.Status().State != Disconnected {
		t.Fatal("state changed for an unknown profile")
	}
}

// Kill switch off: a dead exit is caught before the data plane starts, so no traffic goes into it.
func TestKillSwitchOffChecksExitBeforeDataPlane(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok"}, false)
	e.m.d.VerifyExit = func(context.Context, engine.Exit) error { return errors.New("probe: no answer") }
	_ = e.m.Connect("p")
	e.waitHistory(t, "Failed,Disconnected")
	if s := e.m.Status(); s.LastError == nil || s.LastError.Code != CodeVerifyFailed {
		t.Fatalf("lastError %+v", s.LastError)
	}
	if e.dp.startCount() != 0 {
		t.Fatal("data plane started on an unverified exit")
	}
	e.clean(t)
}

func TestColdWhitelistDoesNotUseSystemDNS(t *testing.T) {
	pe := newPolicyEnv(t)
	pe.pol.Mode = rules.Whitelist
	pe.list.Rules = []rules.Rule{{Kind: rules.Domain, Value: "private.example"}}
	pe.m.d.Resolver = &policy.Resolver{Lookup: func(context.Context, string) ([]netip.Addr, error) {
		t.Error("protected name reached the system resolver")
		return nil, errors.New("offline")
	}}
	if err := pe.m.Connect("p1"); err != nil {
		t.Fatal(err)
	}
	pe.waitState(t, Connected)
	if !slices.Contains(pe.dp.applied().Domains, "private.example") {
		t.Fatal("name missing from initial plan")
	}
}

func TestPlaneExitDuringVerification(t *testing.T) {
	for _, phase := range []string{"connection", "routes"} {
		t.Run(phase, func(t *testing.T) {
			e := newEnv(t, map[string]string{"p": "start-ok"}, false)
			crash := func(ctx context.Context) error {
				e.dp.Stop()
				select {
				case <-ctx.Done():
				case <-time.After(time.Second):
					t.Error("probe was not canceled")
					return errors.New("probe was not canceled")
				}
				return errors.New("misleading route failure")
			}
			e.m.d.Verify = func(ctx context.Context, _ engine.Exit) error {
				if phase == "connection" {
					return crash(ctx)
				}
				return nil
			}
			e.m.d.VerifyRoutes = func(ctx context.Context, _ engine.Exit, _ policy.Plan) error { return crash(ctx) }
			if err := e.m.Connect("p"); err != nil {
				t.Fatal(err)
			}
			e.waitHistory(t, "Failed,Disconnected")
			if last := e.m.Status().LastError; last == nil || last.Code != CodeVerifyFailed || last.Message != "data plane exited during verification: "+phase {
				t.Fatalf("error: %+v", last)
			}
			e.clean(t)
		})
	}
}
