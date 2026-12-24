//go:build linux && !android

package linux

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"go4.org/netipx"

	"splitway/internal/engine"
	"splitway/internal/engine/singbox"
	"splitway/internal/policy"
	"splitway/internal/rules"
)

// Do not fall back to a physical resolver when the tunnel goes away. The engine
// uses TCP DNS for proxies, and a native exit can also carry UDP queries.
func tunnelLookup(x engine.Exit) resolver {
	d := tunnelDialer()
	addr := netip.AddrPortFrom(x.DNS[0], 53).String()
	r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		if len(x.Outbound) != 0 {
			network = "tcp"
		}
		return d.DialContext(ctx, network, addr)
	}}
	family := "ip4"
	if x.HasIPv6 {
		family = "ip"
	}
	return func(ctx context.Context, name string) ([]netip.Addr, error) {
		return r.LookupNetIP(ctx, family, strings.TrimSuffix(name, ".")+".")
	}
}

// LookupConnected reaches only the DNS listener on the existing SplitWay
// device. It needs no privileged IPC and cannot choose an external target.
func LookupConnected(ctx context.Context, name string) ([]netip.Addr, error) {
	return tunnelLookup(engine.Exit{DNS: []netip.Addr{singbox.TunPrefix.Addr().Next().Next()}, HasIPv6: true})(ctx, name)
}

// One resolver per connection. Never carry cached addresses to a different
// server. Exact domains also match connections without a Host header or SNI.
// Wildcards rely on DNS reverse mapping in sing-box.
func resolvePlan(parent context.Context, r *policy.Resolver, x engine.Exit, base policy.Plan) (policy.Plan, bool, error) {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	names := make([]rules.Rule, len(base.Domains))
	for i, name := range base.Domains {
		names[i] = rules.Rule{Kind: rules.Domain, Value: name}
	}
	changed := r.RefreshTunnel(ctx, names, "current", tunnelLookup(x))
	if len(names) == 0 {
		return base, changed, nil
	}
	var b netipx.IPSetBuilder
	for _, p := range base.Prefixes {
		b.AddPrefix(p)
	}
	for _, ips := range r.Snapshot() {
		for _, ip := range ips {
			ip = ip.Unmap()
			if !ip.IsGlobalUnicast() || ip.Is6() && !x.HasIPv6 || singbox.TunPrefix.Contains(ip) ||
				singbox.TunPrefix6.Contains(ip) || slices.Contains(x.DNS, ip) || slices.Contains(x.ServerIPs, ip) {
				continue
			}
			b.Add(ip)
		}
	}
	set, err := b.IPSet()
	if err != nil {
		return base, false, err
	}
	base.Prefixes = set.Prefixes()
	return base, changed, nil
}
