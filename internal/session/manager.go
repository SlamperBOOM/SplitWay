package session

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"sync"
	"time"

	"customvpnclient/internal/engine"
	"customvpnclient/internal/engine/singbox"
	"customvpnclient/internal/platform/windows"
	"customvpnclient/internal/platform/windows/wfp"
	"customvpnclient/internal/policy"
	"customvpnclient/internal/profile"
	"customvpnclient/internal/rules"
)

// Error codes the session reports besides the adapters' own (contracts/ipc-api.md).
const (
	CodePolicyApplyFailed = "POLICY_APPLY_FAILED"
	CodeVerifyFailed      = "VERIFY_FAILED"
	CodeWhitelistEmpty    = "WHITELIST_EMPTY"
)

// Engine is one protocol's exit plus the executable the kill switch must let through.
type Engine struct {
	Adapter engine.Adapter
	Sidecar string
}

// DataPlane runs sing-box (singbox.Supervisor in production).
type DataPlane interface {
	Start(ctx context.Context, config []byte) (exited <-chan struct{}, err error)
	Stop()
}

// Deps are the manager's collaborators. Only Engine knows protocols (Constitution II).
type Deps struct {
	Profiles       func(id string) (profile.Profile, error)
	Secrets        func(ref string) (map[string]string, error)
	Policies       func(id string) (policy.Policy, error)
	Lists          func(id string) (rules.List, error) // the active rule list of a policy
	Resolver       *policy.Resolver                    // nil: domain rules match by name only
	LocalDNS       func() []netip.Addr                 // physical network resolvers (FR-014); nil: none
	RuleDir        string                              // absolute sing-box work dir holding the rule-set files
	RefreshEvery   time.Duration                       // domain re-resolution check, default 1 min
	Engine         func(p profile.Profile) (Engine, error)
	DataPlane      DataPlane
	DataPlaneBin   string // sing-box.exe, permitted by the kill switch
	Filters        windows.FilterManager
	Routes         windows.RouteManager
	Verify         func(ctx context.Context, x engine.Exit) error // Probe.Check
	Publish        func(event string, data any)
	ConnectTimeout time.Duration // default 30 s
	Log            *slog.Logger  // state changes and errors; messages carry no secrets
}

// ErrorInfo is a session error safe to show: messages never contain secrets.
type ErrorInfo struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Status is the session.status result.
type Status struct {
	State     State      `json:"state"`
	ProfileID string     `json:"profileId,omitempty"`
	StartedAt time.Time  `json:"startedAt,omitzero"`
	BytesUp   uint64     `json:"bytesUp"`
	BytesDown uint64     `json:"bytesDown"`
	Attempt   int        `json:"attempt"`
	LastError *ErrorInfo `json:"lastError,omitempty"`
}

// StateEvent is the session.state event.
type StateEvent struct {
	State     State      `json:"state"`
	ProfileID string     `json:"profileId,omitempty"`
	Attempt   int        `json:"attempt"`
	Error     *ErrorInfo `json:"error,omitempty"`
}

// AppliedEvent is the policy.applied event after a live rule edit (SC-004).
type AppliedEvent struct {
	ProfileID  string `json:"profileId"`
	RuleCount  int    `json:"ruleCount"`
	DurationMs int64  `json:"durationMs"`
}

// TrafficEvent is the session.traffic event.
type TrafficEvent struct {
	BytesUp   uint64 `json:"bytesUp"`
	BytesDown uint64 `json:"bytesDown"`
}

// Manager owns the single connection session (FR-022).
type Manager struct {
	d   Deps
	ops sync.Mutex // serializes Connect and Disconnect from concurrent GUI clients
	mu  sync.Mutex // guards st and cur
	st  Status
	cur *run
}

type run struct {
	cancel context.CancelFunc
	done   chan struct{}
	dirty  chan struct{} // buffered 1: a policy or rule list was saved
}

// live is what one connected session was built from.
type live struct {
	eng       Engine
	exited    <-chan struct{}
	profileID string
	key       policyKey
	list      []rules.Rule
	pol       policy.Policy
}

// policyKey holds the settings a running data plane cannot change in place; when one changes
// the session reconnects. Rule edits never need that (FR-011).
type policyKey struct {
	policyID   string
	mode       rules.Mode
	allowLocal bool
	killSwitch bool
}

func keyOf(p profile.Profile, pol policy.Policy) policyKey {
	return policyKey{p.PolicyID, pol.Mode, pol.AllowLocalNetwork, p.KillSwitch}
}

// NewManager returns an idle manager.
func NewManager(d Deps) *Manager {
	if d.ConnectTimeout == 0 {
		d.ConnectTimeout = 30 * time.Second
	}
	if d.Publish == nil {
		d.Publish = func(string, any) {}
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.RefreshEvery == 0 {
		d.RefreshEvery = time.Minute
	}
	return &Manager{d: d, st: Status{State: Disconnected}}
}

// Status returns a snapshot of the session.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.st
}

// Connect starts connecting profileID in the background; progress arrives as events. A running
// session is disconnected first (FR-022).
func (m *Manager) Connect(profileID string) error {
	m.ops.Lock()
	defer m.ops.Unlock()
	if _, err := m.d.Profiles(profileID); err != nil {
		return err
	}
	m.stopCurrent()
	ctx, cancel := context.WithCancel(context.Background())
	r := &run{cancel: cancel, done: make(chan struct{}), dirty: make(chan struct{}, 1)}
	m.mu.Lock()
	m.cur = r
	m.st = Status{State: m.st.State, ProfileID: profileID}
	m.mu.Unlock()
	m.transition(Connect, nil)
	go m.run(ctx, r, profileID)
	return nil
}

// PolicyChanged tells the session that a policy or rule list was saved. A connected session
// rewrites its rule-sets in place and publishes policy.applied (FR-011); a change of mode,
// local network, or kill switch reconnects it.
func (m *Manager) PolicyChanged() {
	m.mu.Lock()
	r := m.cur
	m.mu.Unlock()
	if r != nil {
		select {
		case r.dirty <- struct{}{}:
		default: // already pending; the session reads the latest state anyway
		}
	}
}

// Disconnect ends the session and waits until everything is torn down.
func (m *Manager) Disconnect() error {
	m.ops.Lock()
	defer m.ops.Unlock()
	m.stopCurrent()
	return nil
}

func (m *Manager) stopCurrent() {
	m.mu.Lock()
	r := m.cur
	m.mu.Unlock()
	if r != nil {
		r.cancel()
		<-r.done
	}
}

func (m *Manager) transition(t Trigger, e *ErrorInfo) {
	m.mu.Lock()
	next, err := Next(m.st.State, t)
	if err != nil {
		m.mu.Unlock()
		return
	}
	m.st.State = next
	if e != nil {
		m.st.LastError = e
	}
	if next == Connected {
		m.st.StartedAt = time.Now().UTC()
	}
	ev := StateEvent{State: next, ProfileID: m.st.ProfileID, Attempt: m.st.Attempt, Error: e}
	m.mu.Unlock()
	if e != nil {
		m.d.Log.Warn("session", "state", next, "profile", ev.ProfileID, "code", e.Code, "message", e.Message)
	} else {
		m.d.Log.Info("session", "state", next, "profile", ev.ProfileID)
	}
	m.d.Publish("session.state", ev)
}

// fail reports a failed connect: Failed is published with the error, then Disconnected.
func (m *Manager) fail(e *ErrorInfo) {
	m.transition(Fail, e)
	m.transition(ErrorPublished, nil)
}

func errInfo(err error, fallback string) *ErrorInfo {
	var ee *engine.Error
	if errors.As(err, &ee) {
		return &ErrorInfo{Code: string(ee.Code), Message: ee.Message}
	}
	return &ErrorInfo{Code: fallback, Message: err.Error()}
}

func (m *Manager) run(ctx context.Context, r *run, profileID string) {
	var undo []func()
	teardown := func() {
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
		undo = nil
	}
	defer func() {
		teardown()
		m.mu.Lock()
		if m.cur == r {
			m.cur = nil
		}
		m.mu.Unlock()
		close(r.done)
	}()

	for {
		lv, err := m.connect(ctx, profileID, &undo)
		if err != nil {
			teardown()
			switch {
			case ctx.Err() != nil: // the user disconnected or connected elsewhere
				m.transition(Disconnect, nil)
			case m.Status().State == Reconnecting: // reconnect for a policy change failed
				m.transition(Cancel, err)
			default:
				m.fail(err)
			}
			return
		}
		m.transition(Ready, nil)
		m.warnEmptyWhitelist(lv.pol, lv.list)
		if !m.serve(ctx, r, lv, teardown) {
			return
		}
		teardown()
		m.transition(Drop, nil) // Reconnecting while the changed policy is applied
	}
}

// serve runs a connected session until it ends; it returns true when a policy change needs a
// reconnect.
func (m *Manager) serve(ctx context.Context, r *run, lv *live, teardown func()) bool {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	refresh := time.NewTicker(m.d.RefreshEvery)
	defer refresh.Stop()
	for {
		select {
		case <-ctx.Done():
			teardown()
			m.transition(Disconnect, nil)
			return false
		case ev := <-lv.eng.Adapter.Events():
			switch {
			case ev.Kind == engine.Traffic:
				m.mu.Lock()
				m.st.BytesUp, m.st.BytesDown = ev.BytesUp, ev.BytesDown
				m.mu.Unlock()
			case ev.Kind == engine.StateChanged && !ev.Up:
				m.lost(teardown, "connection lost: "+ev.Reason)
				return false
			}
		case <-lv.exited:
			m.lost(teardown, "connection lost: data plane stopped")
			return false
		case <-tick.C:
			s := m.Status()
			m.d.Publish("session.traffic", TrafficEvent{BytesUp: s.BytesUp, BytesDown: s.BytesDown})
		case <-r.dirty:
			if m.applyEdit(ctx, lv) {
				return true
			}
		case <-refresh.C:
			// Domain answers expire (FR-013a); unchanged answers rewrite nothing.
			if m.d.Resolver != nil && lv.pol.Mode != rules.Off && m.resolve(ctx, lv.list) {
				plan := policy.BuildPlan(lv.pol, lv.list, m.d.Resolver.Snapshot())
				if err := singbox.WriteRuleSets(m.d.RuleDir, plan); err != nil {
					m.warn(CodePolicyApplyFailed, "updating resolved domain addresses failed: "+err.Error())
				}
			}
		}
	}
}

// applyEdit applies a saved policy or rule list to the running session and reports whether a
// reconnect is needed instead.
func (m *Manager) applyEdit(ctx context.Context, lv *live) bool {
	start := time.Now()
	p, err := m.d.Profiles(lv.profileID)
	if err != nil {
		return false // deleted while connected: keep running until the user disconnects
	}
	pol, err := m.d.Policies(p.PolicyID)
	if err != nil {
		m.warn(CodePolicyApplyFailed, "reading the policy failed: "+err.Error())
		return false
	}
	if keyOf(p, pol) != lv.key {
		return true
	}
	if pol.Mode == rules.Off {
		return false
	}
	list, err := m.rulesFor(pol)
	if err != nil {
		m.warn(CodePolicyApplyFailed, "reading the rule list failed: "+err.Error())
		return false
	}
	if err := singbox.WriteRuleSets(m.d.RuleDir, m.plan(ctx, pol, list)); err != nil {
		m.warn(CodePolicyApplyFailed, "applying the rules failed: "+err.Error())
		return false
	}
	lv.list, lv.pol = list, pol
	m.warnEmptyWhitelist(pol, list)
	ms := time.Since(start).Milliseconds()
	m.d.Log.Info("policy applied", "profile", lv.profileID, "rules", len(list), "ms", ms)
	m.d.Publish("policy.applied", AppliedEvent{ProfileID: lv.profileID, RuleCount: len(list), DurationMs: ms})
	return false
}

// warnEmptyWhitelist reports a whitelist without rules: connected, but nothing uses the VPN
// (User Story 3, scenario 2).
func (m *Manager) warnEmptyWhitelist(pol policy.Policy, list []rules.Rule) {
	if pol.Mode == rules.Whitelist && len(list) == 0 {
		m.warn(CodeWhitelistEmpty, "The whitelist is empty: no traffic uses the VPN until you add rules.")
	}
}

func (m *Manager) warn(code, msg string) {
	m.d.Log.Warn("session warning", "code", code, "message", msg)
	m.d.Publish("warning", ErrorInfo{Code: code, Message: msg})
}

// rulesFor loads the rules of pol's active list; none in mode off.
func (m *Manager) rulesFor(pol policy.Policy) ([]rules.Rule, error) {
	id := pol.ActiveListID()
	if id == "" {
		return nil, nil
	}
	if m.d.Lists == nil {
		return nil, errors.New("rule lists are not available")
	}
	l, err := m.d.Lists(id)
	return l.Rules, err
}

// resolveTimeout bounds domain lookups so a slow resolver cannot hold up connect (SC-007);
// what is not resolved in time is retried on the next refresh.
const resolveTimeout = 3 * time.Second

func (m *Manager) resolve(ctx context.Context, list []rules.Rule) bool {
	rctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()
	return m.d.Resolver.Refresh(rctx, list)
}

func (m *Manager) plan(ctx context.Context, pol policy.Policy, list []rules.Rule) policy.Plan {
	var res rules.Resolutions
	if m.d.Resolver != nil && pol.Mode != rules.Off {
		m.resolve(ctx, list)
		res = m.d.Resolver.Snapshot()
	}
	return policy.BuildPlan(pol, list, res)
}

// lost handles an unexpected drop.
// shortcut: no reconnect yet (US1); the drop goes Reconnecting -> Disconnected with lastError.
// US5 (T097) replaces the immediate cancel with the reconnect loop.
func (m *Manager) lost(teardown func(), msg string) {
	teardown()
	m.transition(Drop, nil)
	m.transition(Cancel, &ErrorInfo{Code: string(engine.ServerUnreachable), Message: msg})
}

// connect brings up exit, route, data plane, filters, then verifies. Every step pushes its
// undo, so a failure at any point leaves nothing behind.
func (m *Manager) connect(parent context.Context, profileID string, undo *[]func()) (*live, *ErrorInfo) {
	ctx, cancel := context.WithTimeout(parent, m.d.ConnectTimeout)
	defer cancel()
	fail := func(err error, code string) (*live, *ErrorInfo) {
		return nil, errInfo(err, code)
	}

	p, err := m.d.Profiles(profileID)
	if err != nil {
		return fail(err, string(engine.EngineStartFailed))
	}
	var secrets map[string]string
	if p.SecretRef != "" {
		if secrets, err = m.d.Secrets(p.SecretRef); err != nil {
			return fail(errors.New("cannot read the profile's secrets"), string(engine.EngineStartFailed))
		}
	}
	pol, err := m.d.Policies(p.PolicyID)
	if err != nil {
		return fail(err, CodePolicyApplyFailed)
	}
	list, err := m.rulesFor(pol)
	if err != nil {
		return fail(err, CodePolicyApplyFailed)
	}
	// Before the exit starts, the system resolver still is the local network's (FR-014).
	plan := m.plan(ctx, pol, list)
	var localDNS []netip.Addr
	if m.d.LocalDNS != nil {
		localDNS = m.d.LocalDNS()
	}
	eng, err := m.d.Engine(p)
	if err != nil {
		return fail(err, string(engine.EngineStartFailed))
	}
	if _, err := eng.Adapter.Prepare(ctx, p, secrets); err != nil {
		return fail(err, string(engine.EngineStartFailed))
	}
	*undo = append(*undo, func() { _ = eng.Adapter.Stop(context.Background()) })
	x, err := eng.Adapter.Start(ctx)
	if err != nil {
		return fail(err, string(engine.EngineStartFailed))
	}

	if err := m.d.Routes.AddExitRoute(x.Interface, x.HasIPv6); err != nil {
		return fail(err, CodePolicyApplyFailed)
	}
	*undo = append(*undo, func() { _ = m.d.Routes.RemoveExitRoute(x.Interface) })

	cfg, err := singbox.Compile(singbox.Input{Exit: x, Plan: plan, LocalDNS: localDNS, RuleDir: m.d.RuleDir})
	if err != nil {
		return fail(err, CodePolicyApplyFailed)
	}
	*undo = append(*undo, func() { singbox.RemoveRuleSets(m.d.RuleDir) })
	if err := singbox.WriteRuleSets(m.d.RuleDir, plan); err != nil {
		return fail(err, CodePolicyApplyFailed)
	}
	exited, err := m.d.DataPlane.Start(ctx, cfg)
	if err != nil {
		return fail(err, string(engine.EngineStartFailed))
	}
	*undo = append(*undo, m.d.DataPlane.Stop)

	if p.KillSwitch {
		fs, err := wfp.Plan(wfp.Input{SidecarApps: []string{m.d.DataPlaneBin, eng.Sidecar}, TunInterface: singbox.TunName,
			AllowLocalNetwork: pol.AllowLocalNetwork, ExitHasIPv6: x.HasIPv6})
		if err == nil {
			err = m.d.Filters.Apply(fs)
		}
		*undo = append(*undo, func() { _ = m.d.Filters.RemoveAll() })
		if err != nil {
			return fail(err, CodePolicyApplyFailed)
		}
	}

	if err := m.d.Verify(ctx, x); err != nil {
		return fail(err, CodeVerifyFailed)
	}
	return &live{eng: eng, exited: exited, profileID: profileID, key: keyOf(p, pol), list: list, pol: pol}, nil
}
