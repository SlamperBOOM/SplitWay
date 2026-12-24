package linux

import (
	"context"
	"errors"
	"net/netip"

	"splitway/internal/policy"
)

var ErrReload = errors.New("POLICY_RELOAD: tunnel configuration changed")

// Control lives exactly as long as a single authenticated client socket.
type Control struct {
	Owner   uint32
	Ready   func()
	Traffic func(uint64, uint64)
	Delay   func(int64)
	Updated func()
	Changes <-chan policy.Plan
	Resolve func(context.Context, string) ([]netip.Addr, error)
	Local   func(context.Context, []netip.Prefix) (func(context.Context) bool, error)
}
