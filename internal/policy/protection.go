package policy

import "net/netip"

// Protection describes the traffic that must stay protected while a plan is
// active or being replaced. During replacement Mandatory covers both plans.
type Protection struct {
	Mandatory    []netip.Prefix
	ProbeTargets []netip.Addr
	ExitHasIPv6  bool
	Transition   bool
}
