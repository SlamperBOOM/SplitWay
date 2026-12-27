package session

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/netip"
	"slices"
	"sync"
	"time"

	"splitway/internal/engine"
	"splitway/internal/policy"
	"splitway/internal/profile"
	"splitway/internal/rules"
)

// Error codes the session reports besides the adapters' own (contracts/ipc-api.md).
const (
	CodePolicyApplyFailed = "POLICY_APPLY_FAILED"
	CodeVerifyFailed      = "VERIFY_FAILED"
	CodeWhitelistEmpty    = "WHITELIST_EMPTY"
	CodeFailoverMissing   = "FAILOVER_PROFILE_MISSING"
)

// failoverAfter is the number of failed reconnect attempts in a row before the backup profile
// is connected (FR-018).
const failoverAfter = 3

// SC-006 measures from the third failure, including teardown. Allow
// the previous adapter's release to use up to one third of this window.
const failoverWindow = 15 * time.Second

// Deps are the manager's collaborators. Only Engine knows protocols (Constitution II).
type Deps struct {
	TunnelLookup     func(context.Context, engine.Exit, string) ([]netip.Addr, error)
	CheckProxy       func(context.Context, engine.Exit) error
	HealthEvery      time.Duration
	Profiles         func(id string) (profile.Profile, error)
	Secrets          func(ref string) (map[string]string, error)
	Policies         func(id string) (policy.Policy, bool, error) // policy.Repo.ForProfile
	Lists            func(id string) (rules.List, error)          // the active rule list of a policy
	Resolver         *policy.Resolver                             // nil: domain rules match by name only
	LocalDNS         func() []netip.Addr                          // physical network resolvers (FR-014); nil: none
	RefreshEvery     time.Duration                                // domain re-resolution check, default 1 min
	Engine           func(p profile.Profile) (Engine, error)
	DataPlane        DataPlane
	FlushDNS         func() error // empties the OS DNS cache after the data plane stops; nil: none
	RemoveProtection func() error
	Routes           ExitRoutes
	Verify           func(ctx context.Context, x engine.Exit) error // Probe.Check
	VerifyRoutes     func(context.Context, engine.Exit, policy.Plan) error
	VerifyExit       func(ctx context.Context, x engine.Exit) error // Probe.Exit; nil: skipped
	Publish          func(event string, data any)
	ConnectTimeout   time.Duration                   // default 30 s
	Pause            func(attempt int) time.Duration // wait after a failed reconnect attempt, default reconnectPause
	Log              *slog.Logger                    // state changes and errors; messages carry no secrets
	// Latency check (003 US8); any nil disables it.
	AllProfiles   func() ([]profile.Profile, error)
	ResolveServer Resolver
	Ping          Pinger
	URLTest       URLTester // real delay of proxy profiles and the connected one; nil: ICMP only
}

// ErrorInfo is a session error safe to show: messages never contain secrets.
type ErrorInfo struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Status is the session.status result.
type Status struct {
	TrafficMeta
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
	TrafficMeta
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
	TrafficMeta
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
	// lastLocalDNS: the last physical resolvers seen; only the session goroutine touches it and
	// runs never overlap (stopCurrent waits).
	lastLocalDNS []netip.Addr
	exitIface    string // the adapter of the last started exit, "" for a proxy; read while Connected (guarded by mu)
}

type run struct {
	deadline   time.Time    // first backup attempt only
	handoff    bool         // keep protection across an engine change until the backup verifies
	retryRoute func() error // owned by the session goroutine, after an unconfirmed rollback
	cancel     context.CancelFunc
	done       chan struct{}
	dirty      chan struct{} // buffered 1: a policy or rule list was saved
	net        chan struct{} // buffered 1: the network changed or the PC woke up
}

func (r *run) cleanRoute() error {
	if r.retryRoute == nil {
		return nil
	}
	if err := r.retryRoute(); err != nil {
		return err
	}
	r.retryRoute = nil
	return nil
}

// live is what one connected session was built from.
type live struct {
	reused    bool // same process as before this connection attempt
	eng       Engine
	exited    <-chan struct{}
	x         engine.Exit
	plan      policy.Plan
	edit      time.Time
	profileID string
	backupID  string
	key       policyKey
	list      []rules.Rule
	pol       policy.Policy
}

// policyKey holds the settings a running data plane cannot change in place; when one changes
// the session reconnects. Whitelist edits can also change the TUN routes.
type policyKey struct {
	policyID   string
	mode       rules.Mode
	killSwitch bool
}

func keyOf(p profile.Profile, pol policy.Policy) policyKey {
	return policyKey{p.PolicyID, pol.Mode, p.KillSwitch}
}

// policyOf returns the profile's policy: None without one, and None with a warning for an ID that
// does not exist (004 spec edge case). A read error stays an error (fail-closed).
func (m *Manager) policyOf(p profile.Profile, warnMissing bool) (policy.Policy, error) {
	pol, found, err := m.d.Policies(p.PolicyID)
	if err != nil {
		return policy.Policy{}, err
	}
	if !found && warnMissing {
		m.d.Log.Warn("profile points at a missing policy; routing everything through the VPN", "profile", p.ID, "policy", p.PolicyID)
	}
	return pol, nil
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
	if d.HealthEvery == 0 {
		d.HealthEvery = 30 * time.Second
	}
	if d.RefreshEvery == 0 {
		d.RefreshEvery = time.Minute
	}
	if d.Pause == nil {
		d.Pause = reconnectPause
	}
	return &Manager{d: d, st: Status{State: Disconnected}}
}

// reconnectPause is the wait after failed reconnect attempt n (1-based): 1 s, doubling, at most
// 60 s (FR-023).
func reconnectPause(n int) time.Duration {
	if n > 6 {
		return time.Minute
	}
	return min(time.Second<<(n-1), time.Minute)
}

// Status returns a snapshot of the session.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.st
	if s.TrafficEpoch != "" {
		since := s.SampledAt
		if since.IsZero() {
			since = s.StartedAt
		}
		if time.Since(since) >= sampleExpiry {
			s.TrafficState = trafficUnavailable
			s.SampledAt = time.Time{}
			s.BytesUp, s.BytesDown = 0, 0
		}
	}
	return s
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
	r := &run{cancel: cancel, done: make(chan struct{}), dirty: make(chan struct{}, 1), net: make(chan struct{}, 1)}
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

// CancelReconnect stops a reconnecting session (session.cancelReconnect); it ends Disconnected
// with the kill switch filters removed. Any other state is left alone.
func (m *Manager) CancelReconnect() error {
	m.ops.Lock()
	defer m.ops.Unlock()
	if m.Status().State == Reconnecting {
		m.stopCurrent()
	}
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
	if m.st.TrafficEpoch != "" {
		m.st.TrafficMeta = TrafficMeta{}
		m.st.BytesUp, m.st.BytesDown = 0, 0
	}
	if e != nil {
		m.st.LastError = e
	}
	switch next {
	case Connected:
		m.st.StartedAt = time.Now().UTC()
		if m.exitIface == "" {
			m.st.BytesUp, m.st.BytesDown = 0, 0
			m.st.TrafficMeta = TrafficMeta{TrafficEpoch: rand.Text(), TrafficState: trafficWaiting}
		}
		m.st.Attempt = 0
	case Reconnecting:
		m.st.Attempt = 1
	}
	ev := StateEvent{TrafficMeta: m.st.TrafficMeta, State: next, ProfileID: m.st.ProfileID, Attempt: m.st.Attempt, Error: e}
	m.mu.Unlock()
	if e != nil {
		m.d.Log.Warn("session", "state", next, "profile", ev.ProfileID, "code", e.Code, "message", e.Message)
	} else {
		m.d.Log.Info("session", "state", next, "profile", ev.ProfileID)
	}
	m.d.Publish("session.state", ev)
}

func errInfo(err error, fallback string) *ErrorInfo {
	var ee *engine.Error
	if errors.As(err, &ee) {
		return &ErrorInfo{Code: string(ee.Code), Message: ee.Message}
	}
	return &ErrorInfo{Code: fallback, Message: err.Error()}
}

// stack is a list of undo steps, run newest first.
type stack []func()

func (s *stack) push(f func()) { *s = append(*s, f) }

func (s *stack) run() {
	for i := len(*s) - 1; i >= 0; i-- {
		(*s)[i]()
	}
	*s = nil
}

// plane is the running data plane and the config it was started with.
type plane struct {
	cfg    []byte
	exited <-chan struct{}
	undo   stack
}

func (p *plane) dead() bool {
	select {
	case <-p.exited:
		return true
	default:
		return false
	}
}

func (m *Manager) run(ctx context.Context, r *run, profileID string) {
	var exit stack // engine and exit route
	var pl *plane
	stopPlane := func() {
		if pl != nil {
			pl.undo.run()
			pl = nil
		}
	}
	// teardown stops the data plane (unless kept), then the exit.
	teardown := func(keepPlane bool) {
		if !keepPlane {
			stopPlane()
		}
		exit.run()
	}
	// release lets the newest engine remove what it keeps between reconnect attempts (003 US13).
	var last engine.Adapter
	release := func(parent context.Context, limit time.Duration) bool {
		if rel, ok := last.(engine.Releaser); ok {
			ctx, cancel := context.WithTimeout(parent, limit)
			defer cancel()
			if err := rel.Release(ctx); err != nil {
				m.d.Log.Error("releasing the exit failed", "err", err)
				return false
			}
		}
		last = nil
		return true
	}
	// end tears the session down, kill switch filters last so nothing leaks meanwhile, then reports.
	end := func(t Trigger, e *ErrorInfo) {
		teardown(false)
		release(context.Background(), 30*time.Second)
		if err := r.cleanRoute(); err != nil {
			e = errInfo(err, CodePolicyApplyFailed)
		} else if err := m.d.RemoveProtection(); err != nil {
			m.d.Log.Error("removing kill switch filters failed", "err", err)
		}
		m.transition(t, e)
	}
	defer func() {
		m.mu.Lock()
		if m.cur == r {
			m.cur = nil
		}
		m.mu.Unlock()
		close(r.done)
	}()

	// With the kill switch on, the data plane keeps running while reconnecting: bypassed traffic still
	// works and tunneled traffic fails at the missing exit (User Story 5, scenario 1). With it off,
	// everything stops and direct routing is restored (data-model.md).
	keep := false
	var pending time.Time
	var pendingID, backupID string
	verifyFails := 0           // in a row, this outage
	fails := 0                 // failed attempts in a row of the current profile, this outage
	tried := map[string]bool{} // profiles this outage already failed over from (stops cycles)
	warned := false            // the missing backup was reported this outage
	for {
		lv, err := m.connect(ctx, profileID, &exit, &pl, &last, !pending.IsZero(), r)
		if ctx.Err() != nil { // the user disconnected, cancelled, or connected elsewhere
			end(Disconnect, nil)
			return
		}
		if err != nil {
			deadline := time.Now().Add(failoverWindow)
			switch {
			case m.Status().State == Connecting:
				// Only a connection failure with an opted-in backup enters the
				// reconnect loop. The original request is not a retry.
				if lv != nil && lv.backupID != "" && lv.backupID != profileID {
					keep, backupID = lv.key.killSwitch, lv.backupID
					if keep && pl == nil {
						// No data plane yet: a failed handshake must not leave the
						// machine unprotected throughout the retries.
						if guardErr := m.protectStart(ctx, lv); guardErr != nil {
							end(Fail, errInfo(guardErr, CodePolicyApplyFailed))
							m.transition(ErrorPublished, nil)
							return
						}
					}
					teardown(keep)
					m.transition(Drop, err)
					continue
				}
				end(Fail, err)
				m.transition(ErrorPublished, nil)
				return
			case err.Code == string(engine.AuthFailed): // retrying cannot help (FR-023)
				end(AuthRejected, err)
				m.transition(ErrorPublished, nil)
				return
			case err.Code == CodeVerifyFailed:
				// A kept data plane may be the cause: start it fresh, but once per outage and not on
				// the first failure, since an unreachable server fails every probe and bypassed
				// traffic needs the running plane (US5 scenario 1, 002 lab run 4).
				if verifyFails++; verifyFails == 2 {
					stopPlane()
				}
			}
			teardown(keep) // the kill switch filters stay between attempts (FR-023)
			if fails++; fails >= failoverAfter && ctx.Err() == nil {
				if to, ok := m.failoverTarget(profileID, backupID, tried, &warned); ok {
					// Never race a pending device reset against the next engine.
					if release(ctx, min(failoverWindow/3, time.Until(deadline))) {
						tried[profileID], fails, verifyFails = true, 0, 0
						r.deadline = deadline
						r.handoff = r.handoff || keep || to.KillSwitch
						profileID, backupID = to.ID, to.FailoverProfileID
						err = nil // no delay or stale error from the primary
					} else {
						err = &ErrorInfo{Code: CodePolicyApplyFailed, Message: "Cannot release the previous VPN adapter."}
					}
				}
			}
			if !m.retry(ctx, r, profileID, err) {
				end(Disconnect, nil)
				return
			}
			continue
		}
		r.handoff, backupID = false, lv.backupID
		verifyFails, fails, warned = 0, 0, false
		clear(tried)
		m.transition(Ready, nil)
		if !pending.IsZero() && pendingID == profileID {
			m.applied(lv, pending)
		}
		m.warnEmptyWhitelist(lv.pol, lv.list)
		e, ok := m.serve(ctx, r, lv)
		if !ok {
			end(Disconnect, nil)
			return
		}
		pending, pendingID = lv.edit, profileID
		keep = lv.key.killSwitch && pending.IsZero()
		teardown(keep)
		m.transition(Drop, e)
	}
}

// failoverTarget returns the backup profile of id, unless it has none, it was already left
// this outage (a cycle keeps retrying the current profile, US8 scenario 5), or it no longer
// exists (reported once per outage).
func (m *Manager) failoverTarget(id, backupID string, tried map[string]bool, warned *bool) (profile.Profile, bool) {
	p, err := m.d.Profiles(id)
	if err != nil || p.FailoverProfileID == id || tried[p.FailoverProfileID] {
		return profile.Profile{}, false
	}
	// Deleting a profile also clears references to it. Distinguish that
	// from an explicit opt-out, but never follow a stale reference.
	to := p.FailoverProfileID
	if to == "" {
		if backupID == "" || *warned {
			return profile.Profile{}, false
		}
		to = backupID
	}
	backup, err := m.d.Profiles(to)
	if err != nil && !*warned {
		*warned = true
		m.warn(CodeFailoverMissing, "The backup profile no longer exists; retrying this profile.")
	}
	return backup, err == nil && p.FailoverProfileID != ""
}

// retry waits before the next reconnect attempt on the same profile. A
// network change cuts the wait short. Switching profiles skips it entirely.
func (m *Manager) retry(ctx context.Context, r *run, id string, e *ErrorInfo) bool {
	if e != nil {
		m.mu.Lock()
		n := m.st.Attempt
		m.st.LastError = e // status must expose a failed backup even during back-off
		m.mu.Unlock()
		t := time.NewTimer(m.d.Pause(n))
		defer t.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
		case <-r.net:
		}
	}
	if ctx.Err() != nil {
		return false
	}
	m.mu.Lock()
	from := m.st.ProfileID
	m.st.ProfileID = id
	m.st.Attempt++
	m.st.LastError = e
	ev := StateEvent{State: Reconnecting, ProfileID: id, Attempt: m.st.Attempt, Error: e}
	m.mu.Unlock()
	if id != from {
		m.d.Log.Warn("session failover", "from", from, "to", id)
		m.d.Publish("session.failover", FailoverEvent{From: from, To: id})
	} else {
		m.d.Log.Warn("session", "state", Reconnecting, "attempt", ev.Attempt, "code", e.Code, "message", e.Message)
	}
	m.d.Publish("session.state", ev)
	return true
}

// serve runs a connected session until it ends. ok is false when the session was stopped;
// otherwise it needs a reconnect, with e saying why (nil for a policy change).
func (m *Manager) serve(ctx context.Context, r *run, lv *live) (e *ErrorInfo, ok bool) {
	var adapterTick <-chan time.Time
	var samples <-chan TrafficEvent
	if len(lv.x.Outbound) > 0 {
		sampleCtx, stop := context.WithCancel(ctx)
		defer stop()
		source, _ := m.d.DataPlane.(ProxyTrafficSource)
		samples = pollProxy(sampleCtx, source, lv.exited, lv.reused, m.Status())
	} else {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		adapterTick = tick.C
	}
	refresh := time.NewTicker(m.d.RefreshEvery)
	defer refresh.Stop()
	lost := func(msg string) *ErrorInfo {
		return &ErrorInfo{Code: string(engine.ServerUnreachable), Message: "connection lost: " + msg}
	}
	var health <-chan time.Time
	if len(lv.x.Outbound) > 0 && m.d.CheckProxy != nil {
		t := time.NewTicker(m.d.HealthEvery)
		defer t.Stop()
		health = t.C
	}
	failures := 0
	var result chan error
	healthCtx, cancelHealth := context.WithCancel(ctx)
	defer cancelHealth()
	for {
		select {
		case <-ctx.Done():
			return nil, false
		case ev := <-lv.eng.Adapter.Events():
			switch {
			case ev.Kind == engine.Traffic && samples == nil:
				m.mu.Lock()
				m.st.BytesUp, m.st.BytesDown = ev.BytesUp, ev.BytesDown
				m.mu.Unlock()
			case ev.Kind == engine.StateChanged && !ev.Up:
				return lost(ev.Reason), true
			}
		case <-lv.exited:
			return lost("data plane stopped"), true
		case <-r.net:
			return lost("network changed"), true
		case ev := <-samples:
			select {
			case <-ctx.Done():
				return nil, false
			case <-lv.exited:
				return lost("data plane stopped"), true
			default:
			}
			m.mu.Lock()
			m.st.TrafficMeta = ev.TrafficMeta
			m.st.BytesUp, m.st.BytesDown = ev.BytesUp, ev.BytesDown
			m.mu.Unlock()
			m.d.Publish("session.traffic", ev)
		case <-adapterTick:
			s := m.Status()
			m.d.Publish("session.traffic", TrafficEvent{BytesUp: s.BytesUp, BytesDown: s.BytesDown})
		case <-r.dirty:
			if m.applyEdit(ctx, lv) {
				return nil, true
			}
		case <-health:
			if result == nil {
				result = make(chan error, 1)
				go func(ch chan error) { ch <- m.d.CheckProxy(healthCtx, lv.x) }(result)
			}
		case err := <-result:
			result = nil
			if err == nil {
				failures = 0
			} else if failures++; failures >= 3 {
				return lost("proxy DNS probe failed repeatedly"), true
			}
		case <-refresh.C:
			if m.refresh(ctx, lv) {
				return nil, true
			}
		}
	}
}

// refresh rechecks exact names using the current exit. A changed whitelist
// may change TUN exclusions even when no list file has been edited.
func (m *Manager) refresh(ctx context.Context, lv *live) bool {
	if m.d.Resolver == nil || lv.pol.Mode == rules.Off {
		return false
	}
	plan := m.resolved(ctx, lv)
	if slices.Equal(plan.Prefixes, lv.plan.Prefixes) {
		return false
	}
	if lv.pol.Mode == rules.Whitelist {
		return m.stage(ctx, lv, plan)
	}
	if err := m.d.DataPlane.Update(plan); err != nil {
		m.warn(CodePolicyApplyFailed, "updating resolved addresses failed: "+err.Error())
	} else {
		lv.plan = plan
	}
	return false
}

// applyEdit applies a saved policy or rule list to the running session and reports whether a
// reconnect is needed instead.
func (m *Manager) applyEdit(ctx context.Context, lv *live) bool {
	start := time.Now()
	p, err := m.d.Profiles(lv.profileID)
	if err != nil {
		return false // deleted while connected: keep running until the user disconnects
	}
	pol, err := m.policyOf(p, false)
	if err != nil {
		m.warn(CodePolicyApplyFailed, "reading the policy failed: "+err.Error())
		return false
	}
	switching := keyOf(p, pol) != lv.key
	if !switching && pol.Mode == rules.Off {
		return false
	}
	list, err := m.rulesFor(pol)
	if err != nil {
		m.warn(CodePolicyApplyFailed, "reading the rule list failed: "+err.Error())
		return false
	}
	if !switching && slices.Equal(lv.list, list) {
		return false
	}
	if switching || pol.Mode == rules.Whitelist {
		return m.stage(ctx, lv, policy.BuildPlan(pol, list, nil))
	}
	next := *lv
	next.pol, next.list = pol, list
	plan := m.resolved(ctx, &next)
	if err := m.d.DataPlane.Update(plan); err != nil {
		m.warn(CodePolicyApplyFailed, "applying the rules failed: "+err.Error())
		return false
	}
	lv.list, lv.pol, lv.plan = list, pol, plan
	m.warnEmptyWhitelist(pol, list)
	m.applied(lv, start)
	return false
}

func (m *Manager) applied(lv *live, start time.Time) {
	m.d.Publish("policy.applied", AppliedEvent{ProfileID: lv.profileID, RuleCount: len(lv.list), DurationMs: time.Since(start).Milliseconds()})
}

// Replace LAN permits before removing the old routes. Close access to the
// old TUN too, so no user flow can use its obsolete bypass decision.
func (m *Manager) stage(ctx context.Context, lv *live, next policy.Plan) bool {
	if err := m.protect(ctx, lv, next, true); err != nil {
		m.warn(CodePolicyApplyFailed, "retaining previous policy: "+err.Error())
		return false
	}
	lv.edit = time.Now()
	return true
}

func (m *Manager) protect(ctx context.Context, lv *live, plan policy.Plan, transition bool) error {
	x := lv.x
	must, err := plan.Mandatory(x.DNS, x.Subnets)
	if err != nil {
		return err
	}
	if transition {
		old, err := lv.plan.Mandatory(x.DNS, x.Subnets)
		if err != nil {
			return err
		}
		must = append(must, old...)
	}
	if lv.eng.Protect == nil {
		return errors.New("missing exit protection")
	}
	return lv.eng.Protect(policy.Protection{
		Mandatory:    must,
		ProbeTargets: m.probeTargets(ctx, lv.backupID),
		ExitHasIPv6:  x.HasIPv6,
		Transition:   transition,
	})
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

// rulesFor loads the rules of pol's list; none without a policy.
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

func (m *Manager) resolved(ctx context.Context, lv *live) policy.Plan {
	r := m.d.Resolver
	if r == nil || lv.pol.Mode == rules.Off {
		return policy.BuildPlan(lv.pol, lv.list, nil)
	}
	ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()
	if lv.pol.Mode == rules.Whitelist {
		r.RefreshTunnel(ctx, lv.list, lv.profileID, func(ctx context.Context, host string) ([]netip.Addr, error) {
			if m.d.TunnelLookup == nil {
				return nil, errors.New("no tunnel DNS")
			}
			return m.d.TunnelLookup(ctx, lv.x, host)
		})
	} else {
		r.Refresh(ctx, lv.list)
	}
	return policy.BuildPlan(lv.pol, lv.list, r.Snapshot())
}

// protectStart permits the new engine before it starts (the old filters
// may only allow the old engine). No TUN or LAN traffic can be trusted
// until the new exit's DNS and mandatory routes are known.
func (m *Manager) protectStart(ctx context.Context, lv *live) error {
	if lv.eng.Protect == nil {
		return errors.New("missing exit protection")
	}
	return lv.eng.Protect(policy.Protection{
		Mandatory:    policy.LocalRanges,
		Transition:   true,
		ProbeTargets: m.probeTargets(ctx, lv.backupID),
	})
}

// connect brings up exit, route, data plane, filters, then verifies. Every step pushes its
// undo, so a failure at any point leaves nothing behind. A running data plane (*pl) is kept when
// the new config is the same; otherwise it is replaced. A connection error
// returns the partial attempt for initial retries. Setup and policy errors do not.
func (m *Manager) connect(parent context.Context, profileID string, exit *stack, pl **plane, last *engine.Adapter, editing bool, r *run) (*live, *ErrorInfo) {
	timeout := m.d.ConnectTimeout
	if !r.deadline.IsZero() {
		timeout = min(timeout, time.Until(r.deadline))
		r.deadline = time.Time{}
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, errInfo(err, string(engine.ServerUnreachable))
	}
	fail := func(err error, code string) (*live, *ErrorInfo) {
		return nil, errInfo(err, code)
	}

	if err := r.cleanRoute(); err != nil {
		return fail(err, CodePolicyApplyFailed)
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
	pol, err := m.policyOf(p, true)
	if err != nil {
		return fail(err, CodePolicyApplyFailed)
	}
	list, err := m.rulesFor(pol)
	if err != nil {
		return fail(err, CodePolicyApplyFailed)
	}
	// Compile using names and a scope-matched snapshot only. No DNS before verification.
	var cached rules.Resolutions
	if m.d.Resolver != nil {
		cached = m.d.Resolver.SnapshotFor(pol.Mode == rules.Whitelist, profileID)
	}
	plan := policy.BuildPlan(pol, list, cached)
	var localDNS []netip.Addr
	if m.d.LocalDNS != nil {
		localDNS = m.d.LocalDNS()
	}
	// While the TUN is up (reconnecting with the kill switch) the system names no physical
	// resolver; a changed config would restart the data plane and cut bypassed traffic (US5).
	if len(localDNS) == 0 {
		localDNS = m.lastLocalDNS
	} else {
		m.lastLocalDNS = localDNS
	}
	eng, err := m.d.Engine(p)
	if err != nil {
		return fail(err, string(engine.EngineStartFailed))
	}
	*last = eng.Adapter
	lv := &live{eng: eng, profileID: profileID, backupID: p.FailoverProfileID, key: keyOf(p, pol), list: list, pol: pol, plan: plan}
	if _, err := eng.Adapter.Prepare(ctx, p, secrets); err != nil {
		if engine.CodeOf(err) == engine.ServerUnreachable {
			return lv, errInfo(err, string(engine.ServerUnreachable))
		}
		return fail(err, string(engine.EngineStartFailed))
	}
	exit.push(func() { _ = eng.Adapter.Stop(context.Background()) })
	if r.handoff {
		if err := m.protectStart(ctx, lv); err != nil {
			return fail(err, CodePolicyApplyFailed)
		}
		editing = true // verify through the protected data plane even if the backup disables the kill switch
	}
	x, err := eng.Adapter.Start(ctx)
	if err != nil {
		switch engine.CodeOf(err) {
		case engine.AuthFailed, engine.DriverMissing:
			return fail(err, string(engine.EngineStartFailed))
		default:
			return lv, errInfo(err, string(engine.EngineStartFailed))
		}
	}
	lv.x = x
	m.mu.Lock()
	m.exitIface = x.Interface
	m.mu.Unlock()

	// A proxy exit (an outbound of the data plane, 003 US10) has no adapter of its own: no exit
	// route, nothing to probe before the data plane runs.
	if x.Interface != "" {
		removeRoute := func() {
			if err := m.d.Routes.RemoveExitRoute(x.Interface); err != nil {
				r.retryRoute = func() error { return m.d.Routes.RemoveExitRoute(x.Interface) }
				m.d.Log.Error("residual exit route, retaining protection", "err", err)
			}
		}
		if err := m.d.Routes.AddExitRoute(x.Interface, x.HasIPv6); err != nil {
			if errors.Is(err, ErrRouteRollback) {
				m.d.Log.Error("exit route rollback unconfirmed", "err", err)
				exit.push(removeRoute)
				if p.KillSwitch {
					guard := &live{x: x, plan: plan, eng: eng}
					err = errors.Join(err, m.protect(ctx, guard, plan, true))
				}
			}
			return fail(err, CodePolicyApplyFailed)
		}
		exit.push(removeRoute)
	}
	// Without a kill switch nothing blocks the service's own probe: check the exit before the
	// data plane sends traffic into it. With the kill switch on, filters would block the probe and
	// traffic is blocked meanwhile anyway.
	if !editing && !p.KillSwitch && m.d.VerifyExit != nil && x.Interface != "" {
		if err := m.d.VerifyExit(ctx, x); err != nil {
			return lv, errInfo(err, CodeVerifyFailed)
		}
	}

	previousPlane := *pl
	for pass := 0; ; pass++ {
		cfg, err := m.d.DataPlane.Compile(x, plan, localDNS)
		if err != nil {
			return fail(err, CodePolicyApplyFailed)
		}
		if cur := *pl; cur != nil && bytes.Equal(cur.cfg, cfg) && !cur.dead() {
			// Kept: rule edits made meanwhile reach it through the rule-set files.
			if err := m.d.DataPlane.Update(plan); err != nil {
				return fail(err, CodePolicyApplyFailed)
			}
		} else {
			if cur != nil {
				// A restart drops the TUN for a moment: bypassed targets stop while the kill switch holds.
				m.d.Log.Info("data plane restart", "reason", map[bool]string{true: "exited", false: "config changed"}[cur.dead()])
				cur.undo.run()
			}
			np := &plane{cfg: cfg}
			*pl = np
			np.undo.push(func() {
				m.d.DataPlane.Clear()
				// Pushed first, so it runs after the data plane stopped: answers cached through the VPN go.
				if m.d.FlushDNS != nil {
					if err := m.d.FlushDNS(); err != nil {
						m.d.Log.Warn("DNS cache not flushed", "err", err)
					}
				}
			})
			if err := m.d.DataPlane.Update(plan); err != nil {
				return fail(err, CodePolicyApplyFailed)
			}
			exited, err := m.d.DataPlane.Start(ctx, cfg)
			if err != nil {
				return fail(err, string(engine.EngineStartFailed))
			}
			np.exited = exited
			np.undo.push(m.d.DataPlane.Stop)
		}

		// The filters are not undone here: they stay between reconnect attempts and the session's
		// end removes them (FR-023).

		lv.exited = (*pl).exited
		if p.KillSwitch || editing {
			if err := m.protect(ctx, lv, plan, false); err != nil {
				return fail(err, CodePolicyApplyFailed)
			}
		}
		if err := m.verifyPlane(ctx, lv, plan); err != nil {
			return lv, errInfo(err, CodeVerifyFailed)
		}
		lv.plan = plan
		if pass != 0 {
			break
		}
		next := m.resolved(ctx, lv)
		if slices.Equal(next.Prefixes, plan.Prefixes) {
			break
		}
		if pol.Mode == rules.Whitelist {
			if err := m.protect(ctx, lv, next, true); err != nil {
				return fail(err, CodePolicyApplyFailed)
			}
			editing = true
		}
		plan = next
	}
	if (*pl).dead() || ctx.Err() != nil {
		return lv, &ErrorInfo{Code: CodeVerifyFailed, Message: "connection ended during verification"}
	}
	if !p.KillSwitch {
		if err := m.d.RemoveProtection(); err != nil {
			return fail(err, CodePolicyApplyFailed)
		}
	}
	lv.reused = previousPlane == *pl
	return lv, nil
}

// Cancel outstanding probes when their data plane disappears. A failed
// route lookup after that point is a consequence of losing the tunnel.
func (m *Manager) verifyPlane(parent context.Context, lv *live, plan policy.Plan) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	exited := lv.exited
	go func() {
		select {
		case <-exited:
			cancel()
		case <-ctx.Done():
		}
	}()
	phase := "connection"
	err := m.d.Verify(ctx, lv.x)
	if err == nil && m.d.VerifyRoutes != nil && ctx.Err() == nil {
		phase = "routes"
		err = m.d.VerifyRoutes(ctx, lv.x, plan)
	}
	select {
	case <-exited:
		return errors.New("data plane exited during verification: " + phase)
	default:
		if err != nil {
			return err
		}
		return ctx.Err()
	}
}
