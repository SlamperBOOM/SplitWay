package session

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"customvpnclient/internal/engine"
	"customvpnclient/internal/engine/singbox"
	"customvpnclient/internal/platform/windows"
	"customvpnclient/internal/platform/windows/wfp"
	"customvpnclient/internal/policy"
	"customvpnclient/internal/profile"
)

// Error codes the session reports besides the adapters' own (contracts/ipc-api.md).
const (
	CodePolicyApplyFailed = "POLICY_APPLY_FAILED"
	CodeVerifyFailed      = "VERIFY_FAILED"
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
	r := &run{cancel: cancel, done: make(chan struct{})}
	m.mu.Lock()
	m.cur = r
	m.st = Status{State: m.st.State, ProfileID: profileID}
	m.mu.Unlock()
	m.transition(Connect, nil)
	go m.run(ctx, r, profileID)
	return nil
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

	eng, exited, err := m.connect(ctx, profileID, &undo)
	if err != nil {
		teardown()
		if ctx.Err() != nil { // the user disconnected or connected elsewhere
			m.transition(Disconnect, nil)
			return
		}
		m.fail(err)
		return
	}
	m.transition(Ready, nil)

	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			teardown()
			m.transition(Disconnect, nil)
			return
		case ev := <-eng.Adapter.Events():
			switch {
			case ev.Kind == engine.Traffic:
				m.mu.Lock()
				m.st.BytesUp, m.st.BytesDown = ev.BytesUp, ev.BytesDown
				m.mu.Unlock()
			case ev.Kind == engine.StateChanged && !ev.Up:
				m.lost(teardown, "connection lost: "+ev.Reason)
				return
			}
		case <-exited:
			m.lost(teardown, "connection lost: data plane stopped")
			return
		case <-tick.C:
			s := m.Status()
			m.d.Publish("session.traffic", TrafficEvent{BytesUp: s.BytesUp, BytesDown: s.BytesDown})
		}
	}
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
func (m *Manager) connect(parent context.Context, profileID string, undo *[]func()) (Engine, <-chan struct{}, *ErrorInfo) {
	ctx, cancel := context.WithTimeout(parent, m.d.ConnectTimeout)
	defer cancel()
	fail := func(err error, code string) (Engine, <-chan struct{}, *ErrorInfo) {
		return Engine{}, nil, errInfo(err, code)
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

	cfg, err := singbox.Compile(singbox.Input{Exit: x, AllowLocalNetwork: pol.AllowLocalNetwork})
	if err != nil {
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
	return eng, exited, nil
}
