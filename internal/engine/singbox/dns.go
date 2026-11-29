package singbox

import (
	"net/netip"

	"customvpnclient/internal/policy"
)

// splitDNS keeps DNS consistent with the policy (FR-014): names the policy bypasses are
// answered by the physical network's resolver, tunneled names by the exit's resolver. The
// answers are remembered (reverse_mapping), so a connection to an address a listed wildcard
// name resolved to matches that name (FR-013a).
//
// Without a local resolver every name stays on the VPN resolver: bypassed sites may then get
// answers meant for the VPN side, but no query leaves outside the tunnel.
func splitDNS(c *config, local []netip.Addr, dir string, whitelist bool) {
	c.DNS.ReverseMapping = true
	if whitelist {
		// Unlisted traffic goes direct and the physical network may lack IPv6 (lab 2026-11-29);
		// listed names lose nothing, A records work through the tunnel.
		c.DNS.Strategy = "ipv4_only"
	}
	if len(local) == 0 {
		return
	}
	// No detour: sing-box dials it on the physical interface (auto_detect_interface).
	c.DNS.Servers = append(c.DNS.Servers, dnsServer{Type: "udp", Tag: "local-dns", Server: local[0].String()})
	// Bypassed names get A records only: an exit with IPv6 lifts ipv4_only for the VPN side, but
	// the physical network may have no IPv6, and the TUN accepts a TCP handshake before the
	// direct dial fails (lab 2026-11-29: www.cloudflare.com, curl exit 35 over OpenVPN).
	// shortcut: IPv4-only bypass even on networks with IPv6; detect physical IPv6 if users need it.
	if whitelist {
		c.DNS.Rules = append(c.DNS.Rules, dnsRule{RuleSet: []string{DNSSetTag}, Server: "vpn-dns"})
		c.DNS.Final = "local-dns"
	} else {
		c.DNS.Rules = append(c.DNS.Rules, dnsRule{RuleSet: []string{DNSSetTag}, Server: "local-dns", Strategy: "ipv4_only"})
	}
	c.Route.RuleSet = append(c.Route.RuleSet, localSet(dir, DNSSetTag))
	// sing-box 1.14 requires an explicit resolver for outbounds once DNS rules exist; outbounds
	// get IP destinations from the TUN, so it is rarely used.
	c.Route.DefaultDomainResolver = "vpn-dns"
}

// dnsRules is the content of the DNS rule-set: names only. An ip_cidr item in a DNS rule would
// match answers, and process items would see the Windows DNS client instead of the application.
func dnsRules(p policy.Plan) []headless {
	if len(p.Domains)+len(p.Suffixes) == 0 {
		return []headless{}
	}
	return []headless{{Domain: p.Domains, DomainSuffix: p.Suffixes}}
}
