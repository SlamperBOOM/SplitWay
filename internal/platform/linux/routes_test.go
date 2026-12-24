package linux

import (
	"net/netip"
	"testing"

	"splitway/internal/rules"
)

func TestPlan(t *testing.T) {
	for _, mode := range []rules.Mode{rules.Blacklist, rules.Whitelist} {
		p, err := Plan(mode, []rules.Rule{{Kind: rules.Domain, Value: "Docs.Example.org."}, {Kind: rules.DomainWildcard, Value: "*.example.net"}, {Kind: rules.CIDR, Value: "203.0.113.17/24"}})
		if err != nil || p.Mode != mode || p.RuleCount != 3 || p.Domains[0] != "docs.example.org" || p.Suffixes[0] != ".example.net" || p.Prefixes[0] != netip.MustParsePrefix("203.0.113.0/24") {
			t.Fatal("plan mismatch", p, err)
		}
	}
	if p, err := Plan(rules.Whitelist, []rules.Rule{{Kind: rules.CIDR, Value: "2001:db8:40::1/64"}}); err != nil || len(p.Prefixes) != 1 || p.Prefixes[0] != netip.MustParsePrefix("2001:db8:40::/64") {
		t.Fatal("IPv6 policy", p, err)
	}
	if p, err := Plan(rules.Off, nil); err != nil || p.Mode != rules.Off {
		t.Fatal("off rejected")
	}
}

func TestRejectAmbiguousOrUnsupportedPolicy(t *testing.T) {
	ip := rules.Rule{Kind: rules.IP, Value: "203.0.113.1"}
	for _, c := range []struct {
		m    rules.Mode
		list []rules.Rule
	}{
		{"typo", nil}, {rules.Off, []rules.Rule{ip}}, {rules.Whitelist, []rules.Rule{ip, ip}},
		{rules.Blacklist, []rules.Rule{{Kind: rules.CIDR, Value: "1.1.1.0/24"}}},
		{rules.Whitelist, []rules.Rule{{Kind: rules.CIDR, Value: "198.18.0.0/16"}}},
		{rules.Whitelist, []rules.Rule{{Kind: rules.Domain, Value: "a..b"}}},
		{rules.Blacklist, []rules.Rule{{Kind: rules.App, Value: "C:\\Test.exe"}}},
		{rules.Whitelist, []rules.Rule{{Kind: rules.IP, Value: "fdfe:dcba:9876::1"}}},
	} {
		if _, err := Plan(c.m, c.list); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
}
