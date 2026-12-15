// Package fakeadapter is an engine.Adapter that drives tests/fakeengine. Test-only: used by
// the adapter contract suite, session tests, and integration tests.
package fakeadapter

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"

	"splitway/internal/engine"
	"splitway/internal/engine/sidecar"
	"splitway/internal/profile"
)

// Settings is the profile.Settings shape the fake adapter reads.
type Settings struct {
	Mode string `json:"mode"` // a tests/fakeengine mode
}

// Adapter runs the fake engine binary at Bin.
type Adapter struct {
	Bin string

	mu       sync.Mutex
	mode     string
	exit     engine.Exit
	proc     *sidecar.Process
	lastPID  int
	stopping atomic.Bool
	events   chan engine.Event
}

// New returns an adapter for the fake engine binary.
func New(bin string) *Adapter {
	return &Adapter{Bin: bin, events: make(chan engine.Event, 256)}
}

// Prepare reads the mode from profile settings.
func (a *Adapter) Prepare(_ context.Context, p profile.Profile, _ engine.Secrets) (engine.Exit, error) {
	var s Settings
	if err := json.Unmarshal(p.Settings, &s); err != nil || s.Mode == "" {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "fake profile has no mode")
	}
	x := engine.Exit{
		Interface: "fake0",
		DNS:       []netip.Addr{netip.MustParseAddr("10.8.0.1")},
		ServerIPs: []netip.Addr{netip.MustParseAddr("192.0.2.1")},
	}
	a.mu.Lock()
	a.mode, a.exit = s.Mode, x
	a.mu.Unlock()
	return x, nil
}

// Start launches the fake engine and waits for UP, AUTH_FAILED, exit, or ctx expiry.
func (a *Adapter) Start(ctx context.Context) (engine.Exit, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.proc != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "already started")
	}
	p, err := sidecar.StartProcess(a.Bin, a.mode)
	if err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, err.Error())
	}
	a.lastPID = p.PID()
	a.stopping.Store(false)
	for {
		select {
		case line, ok := <-p.Lines():
			switch {
			case !ok:
				p.Stop(nil)
				return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "engine exited during start")
			case line == "AUTH_FAILED":
				p.Stop(nil)
				return engine.Exit{}, engine.Errorf(engine.AuthFailed, "credentials rejected")
			case line == "UP":
				a.proc = p
				a.emit(engine.Event{Kind: engine.StateChanged, Up: true})
				go a.pump(p)
				return a.exit, nil
			}
		case <-ctx.Done():
			p.Stop(nil)
			return engine.Exit{}, engine.Errorf(engine.ServerUnreachable, "no handshake before deadline")
		}
	}
}

func (a *Adapter) pump(p *sidecar.Process) {
	for line := range p.Lines() {
		var up, down uint64
		if _, err := fmt.Sscanf(line, "TRAFFIC %d %d", &up, &down); err == nil {
			a.emit(engine.Event{Kind: engine.Traffic, BytesUp: up, BytesDown: down})
		} else if strings.TrimSpace(line) != "" {
			continue
		}
	}
	<-p.Done()
	if !a.stopping.Load() {
		a.emit(engine.Event{Kind: engine.StateChanged, Up: false, Reason: "engine exited unexpectedly"})
	}
	a.mu.Lock()
	if a.proc == p {
		a.proc = nil
	}
	a.mu.Unlock()
}

// Stop terminates the engine; idempotent.
func (a *Adapter) Stop(context.Context) error {
	a.stopping.Store(true)
	a.mu.Lock()
	p := a.proc
	a.proc = nil
	a.mu.Unlock()
	if p != nil {
		p.Stop(nil)
	}
	return nil
}

// Events returns the event stream.
func (a *Adapter) Events() <-chan engine.Event { return a.events }

// Leftovers reports whether the last started engine process is still running.
func (a *Adapter) Leftovers() bool {
	a.mu.Lock()
	pid := a.lastPID
	a.mu.Unlock()
	return pid != 0 && sidecar.ProcessAlive(pid)
}

func (a *Adapter) emit(e engine.Event) {
	select {
	case a.events <- e:
	default:
	}
}
