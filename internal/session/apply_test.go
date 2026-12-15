package session

import (
	"context"
	"errors"
	"log/slog"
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

// policyEnv is a connected-session environment whose policy and rule list the test edits.
type policyEnv struct {
	*env
	mu      sync.Mutex
	pol     policy.Policy
	list    rules.List
	applied chan AppliedEvent
}

func newPolicyEnv(t *testing.T) *policyEnv {
	t.Helper()
	pe := &policyEnv{env: newEnv(t, map[string]string{"p1": "start-ok"}, true), applied: make(chan AppliedEvent, 10)}
	pe.pol = policy.Policy{ID: "pol", Name: "Default", Mode: rules.Blacklist, ListID: "bl"}
	pe.list = rules.List{ID: "bl", Name: "bl", Rules: []rules.Rule{{Kind: rules.IP, Value: "203.0.113.7"}}}
	d := &pe.m.d
	d.Policies = func(string) (policy.Policy, bool, error) {
		pe.mu.Lock()
		defer pe.mu.Unlock()
		return pe.pol, true, nil
	}
	d.Lists = func(string) (rules.List, error) { pe.mu.Lock(); defer pe.mu.Unlock(); return pe.list, nil }
	d.LocalDNS = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("192.168.1.1")} }
	states := d.Publish
	d.Publish = func(event string, data any) {
		if event == "policy.applied" {
			pe.applied <- data.(AppliedEvent)
		}
		states(event, data)
	}
	return pe
}

func TestLiveRuleEdit(t *testing.T) {
	pe := newPolicyEnv(t)
	if err := pe.m.Connect("p1"); err != nil {
		t.Fatal(err)
	}
	pe.waitState(t, Connected)
	if plan := pe.dp.applied(); !slices.Contains(plan.Prefixes, netip.MustParsePrefix("203.0.113.7/32")) {
		t.Fatalf("plan at connect lacks the listed IP: %+v", plan)
	}
	if pe.dp.cfg().Mode != rules.Blacklist {
		t.Fatal("data plane did not start in blacklist mode")
	}

	pe.mu.Lock()
	pe.list.Rules = append(pe.list.Rules, rules.Rule{Kind: rules.CIDR, Value: "198.51.100.0/24"})
	pe.mu.Unlock()
	pe.m.PolicyChanged()
	select {
	case ev := <-pe.applied:
		if ev.ProfileID != "p1" || ev.RuleCount != 2 || ev.DurationMs < 0 || ev.DurationMs > 5000 {
			t.Errorf("policy.applied %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no policy.applied event")
	}
	if plan := pe.dp.applied(); !slices.Contains(plan.Prefixes, netip.MustParsePrefix("198.51.100.0/24")) {
		t.Errorf("edit not applied: %+v", plan)
	}
	// Nothing else is touched: same data plane, same engine, still Connected (FR-011).
	if pe.dp.startCount() != 1 || len(pe.adapters) != 1 || strings.Contains(pe.history(), string(Reconnecting)) {
		t.Errorf("edit restarted something: data plane starts %d, engines %d, states %s", pe.dp.startCount(), len(pe.adapters), pe.history())
	}
}

func TestModeChangeReconnects(t *testing.T) {
	pe := newPolicyEnv(t)
	if err := pe.m.Connect("p1"); err != nil {
		t.Fatal(err)
	}
	pe.waitState(t, Connected)
	pe.mu.Lock()
	pe.pol.Mode = rules.Whitelist
	pe.mu.Unlock()
	pe.m.PolicyChanged()
	pe.waitHistory(t, "Connected,Reconnecting,Connected")
	if pe.dp.cfg().Mode != rules.Whitelist {
		t.Errorf("reconnected config is not a whitelist: %+v", pe.dp.cfg())
	}
}

// 004 FR-003, FR-009: clearing the profile's policy reconnects with everything through the VPN.
func TestPolicyClearedReconnects(t *testing.T) {
	pe := newPolicyEnv(t)
	polID := "pol"
	d := &pe.m.d
	profiles := d.Profiles
	d.Profiles = func(id string) (profile.Profile, error) {
		p, err := profiles(id)
		pe.mu.Lock()
		p.PolicyID = polID
		pe.mu.Unlock()
		return p, err
	}
	d.Policies = func(id string) (policy.Policy, bool, error) {
		if id == "" {
			return policy.None, true, nil
		}
		pe.mu.Lock()
		defer pe.mu.Unlock()
		return pe.pol, true, nil
	}
	if err := pe.m.Connect("p1"); err != nil {
		t.Fatal(err)
	}
	pe.waitState(t, Connected)
	pe.mu.Lock()
	polID = ""
	pe.mu.Unlock()
	pe.m.PolicyChanged()
	pe.waitHistory(t, "Connected,Reconnecting,Connected")
	if pe.dp.cfg().Mode != rules.Off || pe.dp.applied().Mode != rules.Off {
		t.Error("policy still active after reconnect")
	}
	pe.dp.mu.Lock()
	defer pe.dp.mu.Unlock()
	if pe.dp.clears != 1 {
		t.Errorf("cleared old rules %d times, want once", pe.dp.clears)
	}
}

// A profile on a policy that no longer exists connects as "no policy" and logs a warning.
func TestMissingPolicyConnectsWithoutRules(t *testing.T) {
	pe := newPolicyEnv(t)
	var logs strings.Builder
	var lmu sync.Mutex
	pe.m.d.Log = slog.New(slog.NewTextHandler(writerFunc(func(b []byte) (int, error) {
		lmu.Lock()
		defer lmu.Unlock()
		return logs.Write(b)
	}), nil))
	pe.m.d.Policies = func(string) (policy.Policy, bool, error) { return policy.None, false, nil }
	if err := pe.m.Connect("p1"); err != nil {
		t.Fatal(err)
	}
	pe.waitState(t, Connected)
	if pe.dp.cfg().Mode != rules.Off || pe.dp.applied().RuleCount != 0 {
		t.Error("missing policy applied rules")
	}
	lmu.Lock()
	defer lmu.Unlock()
	if !strings.Contains(logs.String(), "profile points at a missing policy") {
		t.Errorf("no warning logged:\n%s", logs.String())
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

func TestResolvedDomainRefresh(t *testing.T) {
	pe := newPolicyEnv(t)
	var mu sync.Mutex
	answer := "198.51.100.10"
	pe.m.d.Resolver = &policy.Resolver{TTL: time.Millisecond, Lookup: func(context.Context, string) ([]netip.Addr, error) {
		mu.Lock()
		defer mu.Unlock()
		return []netip.Addr{netip.MustParseAddr(answer)}, nil
	}}
	pe.m.d.RefreshEvery = 20 * time.Millisecond
	pe.list.Rules = []rules.Rule{{Kind: rules.Domain, Value: "bank.example"}}
	if err := pe.m.Connect("p1"); err != nil {
		t.Fatal(err)
	}
	pe.waitState(t, Connected)
	old := netip.MustParsePrefix("198.51.100.10/32")
	next := netip.MustParsePrefix("198.51.100.11/32")
	if plan := pe.dp.applied(); !slices.Contains(plan.Prefixes, old) || !slices.Contains(plan.Domains, "bank.example") {
		t.Fatalf("domain not applied by address and name: %+v", plan)
	}
	mu.Lock()
	answer = "198.51.100.11"
	mu.Unlock()
	for deadline := time.Now().Add(3 * time.Second); !slices.Contains(pe.dp.applied().Prefixes, next); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("changed answer never applied: %+v", pe.dp.applied())
		}
	}
	if slices.Contains(pe.dp.applied().Prefixes, old) {
		t.Error("stale address kept")
	}
}

func TestEmptyWhitelistWarns(t *testing.T) {
	pe := newPolicyEnv(t)
	warnings := make(chan ErrorInfo, 10)
	publish := pe.m.d.Publish
	pe.m.d.Publish = func(event string, data any) {
		if event == "warning" {
			warnings <- data.(ErrorInfo)
		}
		publish(event, data)
	}
	pe.pol.Mode = rules.Whitelist
	pe.list.Rules = nil
	if err := pe.m.Connect("p1"); err != nil {
		t.Fatal(err)
	}
	pe.waitState(t, Connected) // connected anyway: everything goes direct
	select {
	case w := <-warnings:
		if w.Code != CodeWhitelistEmpty {
			t.Errorf("warning %+v", w)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no WHITELIST_EMPTY warning on connect")
	}
	if pe.dp.cfg().Mode != rules.Whitelist {
		t.Error("whitelist config does not send unlisted traffic direct")
	}
	// Adding a rule live clears the condition: no further warning.
	pe.mu.Lock()
	pe.list.Rules = []rules.Rule{{Kind: rules.Domain, Value: "stream.example"}}
	pe.mu.Unlock()
	pe.m.PolicyChanged()
	select {
	case <-pe.applied:
	case <-time.After(5 * time.Second):
		t.Fatal("no verified edit")
	}
	select {
	case w := <-warnings:
		t.Errorf("unexpected warning after adding a rule: %+v", w)
	default:
	}
}

// A profile switched to another policy (profile.update policyId) reconnects with that policy's
// mode and list (US4); profiles keep their own policies.
func TestProfilePolicySwitchReconnects(t *testing.T) {
	pe := newPolicyEnv(t)
	polID := "pol"
	work := policy.Policy{ID: "work", Name: "Work", Mode: rules.Whitelist, ListID: "wl"}
	d := &pe.m.d
	profiles := d.Profiles
	d.Profiles = func(id string) (profile.Profile, error) {
		p, err := profiles(id)
		pe.mu.Lock()
		p.PolicyID = polID
		pe.mu.Unlock()
		return p, err
	}
	d.Policies = func(id string) (policy.Policy, bool, error) {
		pe.mu.Lock()
		defer pe.mu.Unlock()
		if id == "work" {
			return work, true, nil
		}
		return pe.pol, true, nil
	}
	if err := pe.m.Connect("p1"); err != nil {
		t.Fatal(err)
	}
	pe.waitState(t, Connected)
	pe.mu.Lock()
	polID = "work"
	pe.mu.Unlock()
	pe.m.PolicyChanged()
	pe.waitHistory(t, "Connected,Reconnecting,Connected")
	if pe.dp.cfg().Mode != rules.Whitelist {
		t.Errorf("reconnected config is not the whitelist policy's: %+v", pe.dp.cfg())
	}
}

func TestPrivateEditRebuildsRoutesBeforeApplied(t *testing.T) {
	pe := newPolicyEnv(t)
	pe.pol.Mode = rules.Whitelist
	if err := pe.m.Connect("p1"); err != nil {
		t.Fatal(err)
	}
	pe.waitState(t, Connected)
	for i, add := range []bool{true, false} {
		pe.mu.Lock()
		pe.list.Rules = nil
		if add {
			pe.list.Rules = []rules.Rule{{Kind: rules.CIDR, Value: "10.44.0.0/16"}}
		}
		pe.mu.Unlock()
		pe.m.PolicyChanged()
		select {
		case <-pe.applied:
		case <-time.After(5 * time.Second):
			t.Fatal("no verified edit")
		}
		if pe.dp.startCount() != i+2 || pe.m.Status().State != Connected {
			t.Fatal("reported before TUN restart")
		}
		g := pe.guard.snapshot()
		if g.current == nil || g.current.Transition || g.protects(netip.MustParseAddr("10.44.1.2")) != add {
			t.Fatal("protection does not match applied list")
		}
	}
}

func TestWhitelistResolutionAfterVerification(t *testing.T) {
	pe := newPolicyEnv(t)
	pe.pol.Mode = rules.Whitelist
	pe.list.Rules = []rules.Rule{{Kind: rules.Domain, Value: "inside.example"}}
	pe.m.d.Resolver = &policy.Resolver{}
	verified := false
	checks := 0
	pe.m.d.Verify = func(context.Context, engine.Exit) error { verified = true; return nil }
	pe.m.d.VerifyRoutes = func(_ context.Context, _ engine.Exit, plan policy.Plan) error {
		if !verified || pe.m.Status().State != Connecting {
			t.Error("route check must follow the probe and precede Connected")
		}
		verified = false
		checks++
		if checks == 1 && len(plan.Prefixes) != 0 {
			t.Error("unexpected address before tunnel DNS")
		}
		if checks == 2 && (len(plan.Prefixes) != 1 || plan.Prefixes[0].String() != "10.55.3.2/32") {
			t.Errorf("verified wrong prefixes after tunnel DNS: %v", plan.Prefixes)
		}
		return nil
	}
	pe.m.d.TunnelLookup = func(_ context.Context, x engine.Exit, host string) ([]netip.Addr, error) {
		if checks != 1 || !pe.dp.isRunning() || len(x.DNS) == 0 || host != "inside.example" {
			t.Error("early or misdirected DNS")
		}
		return []netip.Addr{netip.MustParseAddr("10.55.3.2")}, nil
	}
	if err := pe.m.Connect("p1"); err != nil {
		t.Fatal(err)
	}
	pe.waitState(t, Connected)
	if checks != 2 {
		t.Fatalf("route checks %d, want initial and resolved plans", checks)
	}
	resolved := netip.MustParsePrefix("10.55.3.2/32")
	if !slices.Contains(pe.dp.applied().Prefixes, resolved) || !slices.Contains(pe.dp.cfg().Mandatory, resolved) {
		t.Fatal("resolved address not protected")
	}
}

func TestUnverifiedPrivateEditStaysProtected(t *testing.T) {
	pe := newPolicyEnv(t)
	pe.pol.Mode = rules.Whitelist
	if err := pe.m.Connect("p1"); err != nil {
		t.Fatal(err)
	}
	pe.waitState(t, Connected)
	pe.env.mu.Lock()
	pe.verify = errors.New("route verification failed")
	pe.env.mu.Unlock()
	pe.mu.Lock()
	pe.list.Rules = []rules.Rule{{Kind: rules.CIDR, Value: "10.44.0.0/16"}}
	pe.mu.Unlock()
	pe.m.PolicyChanged()
	pe.waitAttempt(t, 2)
	select {
	case <-pe.applied:
		t.Fatal("unverified edit reported")
	default:
	}
	if !pe.guard.snapshot().protects(netip.MustParseAddr("10.44.0.1")) {
		t.Fatal("private address unprotected during retry")
	}
}
