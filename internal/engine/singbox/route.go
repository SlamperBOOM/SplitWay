package singbox

import (
	"net/netip"
	"path/filepath"
	"regexp"
	"slices"

	"splitway/internal/policy"
	"splitway/internal/rules"
)

// listRoute sends the targets of the route rule-set to outbound: "bypass" in blacklist mode
// (FR-006), "vpn" in whitelist mode (FR-007). The rule comes after hijack-dns, so DNS is always
// answered by sing-box.
func listRoute(r *routeCfg, dir, outbound string) {
	r.RuleSet = append(r.RuleSet, localSet(dir, RouteSetTag))
	r.Rules = append(r.Rules, routeRule{Action: "route", RuleSet: []string{RouteSetTag}, Outbound: outbound})
	// sing-box decides at start whether to look up processes; a live edit may add the first app
	// rule, so lookups are always on.
	r.FindProcess = true
}

func protectRoutes(r *routeCfg, must []netip.Prefix) {
	var cidrs []string
	for _, p := range must {
		cidrs = append(cidrs, p.String())
	}
	if len(cidrs) > 0 {
		r.Rules = append(r.Rules, routeRule{Action: "route", IPCIDR: cidrs, Outbound: "vpn"})
	}
}

// Direct queries to an exit resolver must traverse the VPN even while local
// rule files reload. System DNS continues to use the split DNS rules.
func routeResolvers(r *routeCfg, dns []netip.Addr, ipv6 bool) {
	var cidrs []string
	for _, a := range dns {
		a = a.Unmap()
		if ipv6 || a.Is4() {
			cidrs = append(cidrs, netip.PrefixFrom(a, a.BitLen()).String())
		}
	}
	if len(cidrs) > 0 {
		r.Rules = slices.Insert(r.Rules, 1, routeRule{Action: "route", IPCIDR: cidrs, Outbound: "vpn"})
	}
}

func localSet(dir, tag string) ruleSetRef {
	return ruleSetRef{Type: "local", Tag: tag, Format: "source", Path: filepath.Join(dir, tag+".json")}
}

// routeRules is the content of the route rule-set: addresses and names in one headless rule
// (sing-box ORs those items), applications in another (process items would be ANDed with them).
// Names match what sing-box sniffs (TLS SNI, HTTP host) or maps back from DNS answers it served.
func routeRules(p policy.Plan) []headless {
	out := []headless{}
	h := headless{Domain: p.Domains, DomainSuffix: p.Suffixes}
	for _, pr := range p.Prefixes {
		h.IPCIDR = append(h.IPCIDR, pr.String())
	}
	if len(h.IPCIDR)+len(h.Domain)+len(h.DomainSuffix) > 0 {
		out = append(out, h)
	}
	return append(out, appRules(p)...)
}

// appRules is the content of the apps rule-set: the app rules alone.
func appRules(p policy.Plan) []headless {
	if len(p.Apps) > 0 && rules.IsUnixApp(p.Apps[0]) {
		return []headless{{ProcessPath: p.Apps}}
	}
	var apps []string
	for _, a := range p.Apps {
		apps = append(apps, appRegex(a))
	}
	if len(apps) == 0 {
		return []headless{}
	}
	return []headless{{ProcessPathRegex: apps}}
}

// appsIPv4Only refuses IPv6 from bypassed applications (blacklist on an exit with IPv6, US12).
// Applications resolve through the Windows DNS client, so they get AAAA answers from the exit
// resolver; their IPv6 would go to a physical network that often has none and hang. A reset
// makes them fall back to IPv4 at once. The rule comes before sniff: a TUN connection rejected
// after sniffing was already accepted and is only closed. no_drop keeps the reset: by default
// sing-box drops instead after 50 rejects in 30 s, which brings the hang back.
func appsIPv4Only(r *routeCfg, dir string) {
	r.RuleSet = append(r.RuleSet, localSet(dir, AppSetTag))
	r.Rules = slices.Insert(r.Rules, 0, routeRule{Action: "reject", IPVersion: 6, RuleSet: []string{AppSetTag}, NoDrop: true})
}

// appRegex matches an app rule's folder subtree, or only the executable itself where
// rules.AppScope says so (FR-008a). Case-insensitive like Windows paths, which process_path is not.
func appRegex(path string) string {
	if folder, whole := rules.AppScope(path); whole {
		return `(?i)^` + regexp.QuoteMeta(folder+`\`)
	}
	return `(?i)^` + regexp.QuoteMeta(path) + `$`
}
