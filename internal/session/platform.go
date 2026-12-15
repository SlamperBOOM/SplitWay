package session

import (
	"errors"

	"splitway/internal/engine"
	"splitway/internal/policy"
)

// Engine binds an exit to the platform's protection for that exit. Only the
// platform knows which processes or interfaces need permission to send traffic.
type Engine struct {
	Adapter engine.Adapter
	Protect func(policy.Protection) error
}

// ExitRoutes installs connectivity for an interface exit. An implementation
// that needs no extra route can leave the network unchanged.
type ExitRoutes interface {
	AddExitRoute(name string, ipv6 bool) error
	RemoveExitRoute(name string) error
}

// ErrRouteRollback requires protected cleanup even though AddExitRoute failed.
var ErrRouteRollback = errors.New("exit route rollback unconfirmed")

type NetEventKind int

const (
	NetworkChanged NetEventKind = iota + 1
	Resume
)

type NetEvent struct {
	Kind      NetEventKind
	Interface string
}

// NotifyNetwork coalesces changes while the manager is busy. Drop events
// while idle or connecting so the session's own setup cannot trigger a retry.
func (m *Manager) NotifyNetwork(ev NetEvent) {
	m.mu.Lock()
	r, st := m.cur, m.st.State
	m.mu.Unlock()
	m.d.Log.Info("network event", "kind", ev.Kind, "interface", ev.Interface, "state", st)
	if r != nil && (st == Connected || st == Reconnecting) {
		select {
		case r.net <- struct{}{}:
		default:
		}
	}
}
