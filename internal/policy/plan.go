package policy

import (
	"net/netip"
	"slices"

	"go4.org/netipx"

	"splitway/internal/rules"
)

// Plan is the engine-neutral routing plan: the targets of the active list, which all get the
// mode's "listed" action (blacklist: bypass, whitelist: tunnel). Engine compilers consume it.
type Plan struct {
	Mode      rules.Mode
	RuleCount int
	Apps      []string       // app rule paths; each covers its folder subtree (rules.AppScope)
	Prefixes  []netip.Prefix // ip and cidr rules plus resolved domain addresses, merged and sorted
	Domains   []string       // exact domain rules, matched by name too (sniffed or DNS-mapped)
	Suffixes  []string       // wildcard rules as ".example.com": subdomains only
}

// BuildPlan turns a policy, its active list's normalized rules, and the resolver snapshot into a
// plan. Domain rules apply by resolved address (FR-013a) and also by name.
func BuildPlan(p Policy, list []rules.Rule, res rules.Resolutions) Plan {
	plan := Plan{Mode: p.Mode}
	if p.Mode != rules.Blacklist && p.Mode != rules.Whitelist {
		plan.Mode = rules.Off
		return plan
	}
	plan.RuleCount = len(list)
	var b netipx.IPSetBuilder
	addAll := func(as []netip.Addr) {
		for _, a := range as {
			b.Add(a.Unmap())
		}
	}
	for _, r := range list {
		switch r.Kind {
		case rules.App:
			plan.Apps = append(plan.Apps, r.Value)
		case rules.IP:
			if a, err := netip.ParseAddr(r.Value); err == nil {
				b.Add(a.Unmap())
			}
		case rules.CIDR:
			if pr, err := netip.ParsePrefix(r.Value); err == nil {
				b.AddPrefix(pr.Masked())
			}
		case rules.Domain:
			plan.Domains = append(plan.Domains, r.Value)
			addAll(res[r.Value])
		case rules.DomainWildcard:
			plan.Suffixes = append(plan.Suffixes, r.Value[1:]) // "*.example.com" -> ".example.com"
			addAll(res[r.Value])
		}
	}
	if set, err := b.IPSet(); err == nil { // only fails on invalid input, which is skipped above
		plan.Prefixes = set.Prefixes()
	}
	return plan
}

// Captured adds private unicast ranges to a live whitelist's TUN coverage.
// DNS may start returning private addresses after connect. Matching traffic
// still goes through the VPN and unlisted LAN traffic takes the direct outbound.
// Broadcast, multicast and link-local discovery remain directly reachable.
func (p Plan) Captured(must []netip.Prefix) []netip.Prefix {
	if p.Mode != rules.Whitelist {
		return must
	}
	out := slices.Clone(must)
	for _, prefix := range LocalRanges {
		if prefix.Addr().IsPrivate() {
			out = append(out, prefix)
		}
	}
	return out
}

// Mandatory returns the union of the exit's networks, all its DNS addresses and
// listed destinations in whitelist mode. Server endpoints are handled by the adapter.
func (p Plan) Mandatory(dns []netip.Addr, subnets []netip.Prefix) ([]netip.Prefix, error) {
	var b netipx.IPSetBuilder
	for _, a := range dns {
		b.Add(a.Unmap())
	}
	for _, pr := range subnets {
		b.AddPrefix(pr.Masked())
	}
	if p.Mode == rules.Whitelist {
		for _, pr := range p.Prefixes {
			b.AddPrefix(pr.Masked())
		}
	}
	set, err := b.IPSet()
	if err != nil {
		return nil, err
	}
	return set.Prefixes(), nil
}
