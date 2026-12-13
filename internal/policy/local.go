package policy

import (
	"net/netip"
	"slices"

	"go4.org/netipx"
)

// LocalRanges are bypass candidates. LocalBypass subtracts all mandatory VPN addresses.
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

// LocalBypass supplies the exact same LAN exceptions to TUN and WFP.
func LocalBypass(mandatory []netip.Prefix) ([]netip.Prefix, error) {
	var b netipx.IPSetBuilder
	for _, pr := range LocalRanges {
		b.AddPrefix(pr)
	}
	for _, pr := range mandatory {
		b.RemovePrefix(pr)
	}
	set, err := b.IPSet()
	if err != nil {
		return nil, err
	}
	return set.Prefixes(), nil
}
