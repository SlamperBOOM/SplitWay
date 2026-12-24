package linux

import (
	"context"
	"fmt"
	"net/netip"
	"strings"

	"splitway/internal/policy"
)

// Replace is an atomic transition between a fully locked session and the
// connected Windows-compatible LAN policy. A failed batch leaves the old
// rules in place. A reconnect may only reuse a guard with the same owner.
func (f Firewall) Replace(ctx context.Context, uid uint32, mandatory []netip.Prefix, lan bool) (func(context.Context) bool, error) {
	if _, err := f.snapshot(ctx, uid); err != nil {
		return nil, err
	}
	plan, err := firewallPlan(uid, f.GID)
	if err != nil {
		return nil, err
	}
	if lan {
		extra, e := lanRules(uid, mandatory)
		if e != nil {
			return nil, ErrFirewall
		}
		plan += extra
	}
	if _, err = f.Execute(ctx, "delete table inet "+guardTable+"\n"+plan, "-f", "-"); err != nil {
		return nil, ErrFirewall
	}
	return f.watch(ctx, uid)
}

func lanRules(uid uint32, must []netip.Prefix) (string, error) {
	routes, err := policy.LocalBypass(must)
	if err != nil {
		return "", err
	}
	var a, b []string
	for _, p := range routes {
		if p.Addr().Is4() {
			a = append(a, p.String())
		} else {
			b = append(b, p.String())
		}
	}
	prefix := fmt.Sprintf("add rule inet splitway_guard owner_%d ", uid)
	var buf strings.Builder
	for _, proto := range []string{"udp", "tcp"} {
		buf.WriteString(prefix + proto + " dport { 53, 853 } drop\n")
	}
	if len(a) > 0 {
		buf.WriteString(prefix + "ip daddr { " + strings.Join(a, ", ") + " } accept\n")
	}
	if len(b) > 0 {
		buf.WriteString(prefix + "ip6 daddr { " + strings.Join(b, ", ") + " } accept\n")
	}
	return buf.String(), nil
}
