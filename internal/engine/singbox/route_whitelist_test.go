package singbox

import (
	"encoding/json"
	"net/netip"
	"slices"
	"testing"

	"splitway/internal/engine"
	"splitway/internal/policy"
	"splitway/internal/rules"
)

func init() {
	cases["awg-whitelist-corpus"] = Input{Exit: awgExit, Plan: corpusPlan(rules.Whitelist), LocalDNS: lanDNS, RuleDir: goldenRuleDir}
	cases["ovpn-whitelist-ipv6"] = Input{Exit: engine.Exit{Interface: "OpenVPN Data Channel Offload", DNS: addrs("10.8.0.1"),
		ServerIPs: addrs("203.0.113.5"), HasIPv6: true}, Plan: corpusPlan(rules.Whitelist), LocalDNS: lanDNS, RuleDir: goldenRuleDir}
	cases["awg-whitelist-empty-noresolver"] = Input{Exit: awgExit, Plan: policy.Plan{Mode: rules.Whitelist}, RuleDir: goldenRuleDir}
}

// FR-007: only listed targets use the exit; everything else goes direct.
func TestWhitelistRouteRules(t *testing.T) {
	c, _ := compile(t, cases["awg-whitelist-corpus"])
	if c.Route.Final != "bypass" {
		t.Errorf("final %q, want bypass", c.Route.Final)
	}
	last := c.Route.Rules[len(c.Route.Rules)-1]
	if last["outbound"] != "vpn" || !slices.Equal(anyStrings(last["rule_set"]), []string{RouteSetTag}) {
		t.Errorf("last route rule %v, want rule_set %s -> vpn", last, RouteSetTag)
	}
	// The verification probe queries the exit resolver; it must really cross the tunnel instead
	// of being answered by the local resolver (FR-017), so that address is routed raw to the exit
	// before DNS hijacking.
	probe, hijack := -1, -1
	for i, r := range c.Route.Rules {
		if r["outbound"] == "vpn" && probe < 0 && slices.Contains(anyStrings(r["ip_cidr"]), "1.1.1.1/32") && slices.Contains(anyStrings(r["ip_cidr"]), "1.0.0.1/32") {
			probe = i
		}
		if r["action"] == "hijack-dns" {
			hijack = i
		}
	}
	if probe < 0 || probe > hijack {
		t.Errorf("exit resolver not routed to the exit before hijack-dns: %v", c.Route.Rules)
	}
	if !slices.Contains(c.Inbounds[0].RouteExcludeAddress, "198.51.100.77/32") {
		t.Error("VPN server not excluded from the TUN")
	}
}

func TestWhitelistDNS(t *testing.T) {
	v := compileDNSView(t, cases["awg-whitelist-corpus"])
	if v.DNS.Final != "local-dns" {
		t.Errorf("unlisted names must use the local resolver (FR-014), final = %q", v.DNS.Final)
	}
	if len(v.DNS.Rules) != 1 || v.DNS.Rules[0].Server != "vpn-dns" || !slices.Equal(v.DNS.Rules[0].RuleSet, []string{DNSSetTag}) {
		t.Errorf("dns rules %+v, want rule_set %s -> vpn-dns", v.DNS.Rules, DNSSetTag)
	}
	if !v.DNS.ReverseMapping {
		t.Error("reverse_mapping off: listed wildcard names would match only when sniffed")
	}
}

// Unlisted names go direct, and the physical network may lack IPv6 even when the exit has it
// (lab 2026-11-29), so whitelist answers are A records only.
func TestWhitelistIPv4OnlyDNS(t *testing.T) {
	_, raw := compile(t, cases["ovpn-whitelist-ipv6"])
	var v struct {
		DNS struct {
			Strategy string `json:"strategy"`
		} `json:"dns"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if v.DNS.Strategy != "ipv4_only" {
		t.Errorf("dns strategy %q, want ipv4_only", v.DNS.Strategy)
	}
}

func TestWhitelistWithoutLocalResolver(t *testing.T) {
	// No local resolver: names resolve through the tunnel; nothing is sent outside it.
	v := compileDNSView(t, cases["awg-whitelist-empty-noresolver"])
	if v.DNS.Final != "vpn-dns" || len(v.DNS.Rules) != 0 {
		t.Errorf("dns %+v", v.DNS)
	}
}

func TestMandatoryRoutes(t *testing.T) {
	for _, mode := range []rules.Mode{rules.Whitelist, rules.Blacklist} {
		x := awgExit
		x.HasIPv6 = true
		x.DNS = addrs("10.4.4.4", "fd00::2")
		x.Subnets = []netip.Prefix{netip.MustParsePrefix("10.55.0.1/24")}
		c, _ := compile(t, Input{Exit: x, Plan: policy.Plan{Mode: mode}, RuleDir: goldenRuleDir})
		for _, addr := range addrs("10.4.4.4", "fd00::2", "10.55.0.3") {
			found := false
			for _, r := range c.Route.Rules {
				if r["outbound"] == "bypass" {
					break
				}
				for _, prefix := range anyStrings(r["ip_cidr"]) {
					if netip.MustParsePrefix(prefix).Contains(addr) && r["outbound"] == "vpn" {
						found = true
					}
				}
			}
			if !found || excluded(t, c.Inbounds[0].RouteExcludeAddress).Contains(addr) {
				t.Errorf("%v not protected in %v", addr, mode)
			}
		}
	}
}
