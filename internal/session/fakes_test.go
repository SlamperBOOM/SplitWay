package session

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"

	"splitway/internal/engine"
	"splitway/internal/policy"
	"splitway/internal/profile"
	"splitway/internal/rules"
)

// Each attempt gets its own adapter. The test controls exactly when an exit
// dies, so a reconnect cannot race the next profile change.
type fakeAdapter struct {
	mode    string
	exit    engine.Exit
	events  chan engine.Event
	running atomic.Bool
}

func (a *fakeAdapter) Prepare(_ context.Context, p profile.Profile, _ engine.Secrets) (engine.Exit, error) {
	if err := json.Unmarshal(p.Settings, &a.mode); err != nil {
		return engine.Exit{}, err
	}
	a.exit = engine.Exit{
		Interface: "fake0",
		DNS:       []netip.Addr{netip.MustParseAddr("10.8.0.1")},
		ServerIPs: []netip.Addr{netip.MustParseAddr("192.0.2.1")},
	}
	return a.exit, nil
}

func (a *fakeAdapter) Start(ctx context.Context) (engine.Exit, error) {
	switch a.mode {
	case "fail-auth":
		return engine.Exit{}, engine.Errorf(engine.AuthFailed, "credentials rejected")
	case "hang":
		<-ctx.Done()
		return engine.Exit{}, engine.Errorf(engine.ServerUnreachable, "no handshake before deadline")
	case "start-ok":
		a.running.Store(true)
		a.events <- engine.Event{Kind: engine.StateChanged, Up: true}
		a.events <- engine.Event{Kind: engine.Traffic, BytesUp: 100, BytesDown: 200}
		return a.exit, nil
	default:
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "engine exited during start")
	}
}

func (a *fakeAdapter) Events() <-chan engine.Event { return a.events }

func (a *fakeAdapter) drop() {
	if a.running.Swap(false) {
		a.events <- engine.Event{Kind: engine.StateChanged, Reason: "engine exited unexpectedly"}
	}
}

func (a *fakeAdapter) Stop(context.Context) error {
	a.running.Store(false)
	return nil
}

type fakeRoutes struct {
	mu     sync.Mutex
	active map[string]bool
}

func (r *fakeRoutes) AddExitRoute(name string, ipv6 bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active == nil {
		r.active = make(map[string]bool)
	}
	if _, exists := r.active[name]; exists {
		return errors.New("exit route already installed")
	}
	r.active[name] = ipv6
	return nil
}

func (r *fakeRoutes) RemoveExitRoute(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.active, name)
	return nil
}

func (r *fakeRoutes) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.active)
}

type guardState struct {
	current *policy.Protection
	applies int
	removes int
}

func (s guardState) protects(ip netip.Addr) bool {
	return s.current != nil && slices.ContainsFunc(s.current.Mandatory, func(p netip.Prefix) bool {
		return p.Contains(ip)
	})
}

type fakeGuard struct {
	mu       sync.Mutex
	state    guardState
	applyErr error
}

func (g *fakeGuard) apply(p policy.Protection) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.state.applies++
	if g.applyErr != nil {
		return g.applyErr
	}
	g.state.current = &p
	return nil
}

func (g *fakeGuard) remove() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.state.current = nil
	g.state.removes++
	return nil
}

func (g *fakeGuard) snapshot() guardState {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.state
}

// The config determines when an existing plane can be reused. List contents
// are updated independently, except for prefixes affecting mandatory routes.
type planeConfig struct {
	Exit      engine.Exit
	Mode      rules.Mode
	LocalDNS  []netip.Addr
	Mandatory []netip.Prefix
}

type dataPlane struct {
	mu     sync.Mutex
	config planeConfig
	plan   policy.Plan
	exited chan struct{}
	starts int
	clears int
}

func (d *dataPlane) Compile(x engine.Exit, plan policy.Plan, localDNS []netip.Addr) ([]byte, error) {
	must, err := plan.Mandatory(x.DNS, x.Subnets)
	if err != nil {
		return nil, err
	}
	return json.Marshal(planeConfig{Exit: x, Mode: plan.Mode, LocalDNS: localDNS, Mandatory: must})
}

func (d *dataPlane) Update(plan policy.Plan) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.plan = plan
	return nil
}

func (d *dataPlane) Clear() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.plan = policy.Plan{}
	d.clears++
}

func (d *dataPlane) Start(_ context.Context, cfg []byte) (<-chan struct{}, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.exited != nil {
		return nil, errors.New("data plane still running")
	}
	var next planeConfig
	if err := json.Unmarshal(cfg, &next); err != nil {
		return nil, err
	}
	if next.Mode != d.plan.Mode {
		return nil, errors.New("plan missing before start")
	}
	d.config, d.exited = next, make(chan struct{})
	d.starts++
	return d.exited, nil
}

func (d *dataPlane) Stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.exited != nil {
		close(d.exited)
		d.exited = nil
	}
}

// Published plans and configs are immutable after assignment.
func (d *dataPlane) isRunning() bool      { d.mu.Lock(); defer d.mu.Unlock(); return d.exited != nil }
func (d *dataPlane) startCount() int      { d.mu.Lock(); defer d.mu.Unlock(); return d.starts }
func (d *dataPlane) cfg() planeConfig     { d.mu.Lock(); defer d.mu.Unlock(); return d.config }
func (d *dataPlane) applied() policy.Plan { d.mu.Lock(); defer d.mu.Unlock(); return d.plan }
