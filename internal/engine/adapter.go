package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"

	"splitway/internal/profile"
)

// Adapter is the contract every protocol exit implements (contracts/engine-adapter.md).
// Nothing outside an adapter package may mention a protocol by name.
type Adapter interface {
	// Prepare validates the profile, resolves binaries and server names; no other network
	// side effects. The returned Exit holds what is known before connecting.
	Prepare(ctx context.Context, p profile.Profile, secrets Secrets) (Exit, error)
	// Start launches the engine and returns once the exit is usable or has failed. The returned
	// Exit is final (for example DNS pushed by the server). On failure it returns an *Error
	// and leaves no process, live tunnel, or filter behind. An idle device may be reused.
	Start(ctx context.Context) (Exit, error)
	// Stop is idempotent and terminates child processes within 5 s, then force-kills.
	Stop(ctx context.Context) error
	// Events emits StateChanged, Traffic, and Error events. Adapters never retry.
	Events() <-chan Event
}

// Outbounder is an adapter whose exit is a data-plane outbound (003 US10). The latency check
// sends a real request through that outbound instead of an ICMP echo.
type Outbounder interface {
	// Outbound builds the outbound like Prepare, without keeping any state.
	Outbound(ctx context.Context, p profile.Profile, secrets Secrets) (json.RawMessage, error)
}

// LatencyTarget requests a measurement through either a proxy outbound or
// the active tunnel. The outbound may contain secrets and must not be logged.
type LatencyTarget struct {
	Outbound  json.RawMessage
	Interface string
}

// Releaser clears any session configuration the adapter keeps between reconnect attempts.
// The session manager calls Release once, after Stop, when the session ends or fails over.
type Releaser interface {
	Release(ctx context.Context) error
}

// Secrets are in-memory secret values (private key, password); never logged or put on
// a command line.
type Secrets map[string]string

// Exit tells the data plane how to reach the VPN. Exactly one of Outbound or Interface is set.
type Exit struct {
	Outbound  json.RawMessage // native sing-box outbound/endpoint
	Interface string          // OS adapter name for a bind_interface direct outbound
	DNS       []netip.Addr    // resolver reachable only through this exit (FR-014)
	HasIPv6   bool            // drives FR-015
	ServerIPs []netip.Addr    // always bypass the tunnel so the VPN can reach its server
	Subnets   []netip.Prefix  // the tunnel's own address prefixes: they stay in the tunnel (004 FR-007)
}

// EventKind distinguishes adapter events.
type EventKind int

// Event kinds.
const (
	StateChanged EventKind = iota + 1
	Traffic
	ErrorEvent
)

// Event is emitted on Adapter.Events.
type Event struct {
	Kind EventKind
	// StateChanged: Up is true only when the exit can carry traffic; Reason explains a drop.
	Up     bool
	Reason string
	// Traffic: cumulative byte counters.
	BytesUp, BytesDown uint64
	// ErrorEvent.
	Err error
}

// ErrorCode is a stable error code shared with the IPC layer.
type ErrorCode string

// Typed start errors (rule 1).
const (
	AuthFailed        ErrorCode = "AUTH_FAILED"
	ServerUnreachable ErrorCode = "SERVER_UNREACHABLE"
	EngineStartFailed ErrorCode = "ENGINE_START_FAILED"
	// DriverMissing: the network driver the protocol needs is not installed (003 US13); the
	// installation needs a repair.
	DriverMissing ErrorCode = "DRIVER_MISSING"
)

// Error is a typed adapter error. errors.Is(err, &Error{Code: AuthFailed}) matches by code.
type Error struct {
	Code    ErrorCode
	Message string // never contains secrets
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Message }

// Is matches any *Error with the same code.
func (e *Error) Is(target error) bool {
	var t *Error
	return errors.As(target, &t) && t.Code == e.Code
}

// Errorf builds a typed adapter error.
func Errorf(code ErrorCode, msg string) *Error { return &Error{Code: code, Message: msg} }

// CodeOf returns the code of a typed error, or "" if err is not one.
func CodeOf(err error) ErrorCode {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}
