package session

import (
	"context"
	"net/netip"

	"splitway/internal/engine"
	"splitway/internal/policy"
)

// DataPlane applies a plan to traffic. Compile returns an opaque configuration:
// equal bytes allow the running plane to be reused. Update must also work
// before Start and on live edits that don't require a new configuration.
type DataPlane interface {
	Compile(exit engine.Exit, plan policy.Plan, localDNS []netip.Addr) ([]byte, error)
	Update(plan policy.Plan) error
	Clear()
	Start(ctx context.Context, config []byte) (exited <-chan struct{}, err error)
	Stop()
}
