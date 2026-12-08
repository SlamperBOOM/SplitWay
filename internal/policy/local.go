package policy

import (
	"net/netip"
	"slices"
)

// LocalRanges always bypass the tunnel and the kill switch always permits them (004 FR-006).
// The sing-box compiler cuts the exit's DNS, the tunnel's subnets and whitelisted prefixes out
// of them (FR-007, FR-008). Loopback is handled apart and never routed.
var LocalRanges = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("255.255.255.255/32"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("ff00::/8"),
}

// IsLocal reports whether a lies in LocalRanges.
func IsLocal(a netip.Addr) bool {
	a = a.Unmap()
	return slices.ContainsFunc(LocalRanges, func(p netip.Prefix) bool { return p.Contains(a) })
}
