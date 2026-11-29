package singbox

import (
	"encoding/json"
	"slices"
	"testing"

	"customvpnclient/internal/policy"
	"customvpnclient/internal/rules"
)

type dnsView struct {
	DNS struct {
		Servers []struct {
			Type, Tag, Server, Detour string
		} `json:"servers"`
		Rules []struct {
			RuleSet  []string `json:"rule_set"`
			Server   string   `json:"server"`
			Strategy string   `json:"strategy"`
		} `json:"rules"`
		Final          string `json:"final"`
		ReverseMapping bool   `json:"reverse_mapping"`
	} `json:"dns"`
}

func compileDNSView(t *testing.T, in Input) dnsView {
	t.Helper()
	_, raw := compile(t, in)
	var v dnsView
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// FR-014: names the blacklist bypasses are resolved by the local network's resolver, all
// others by the exit's resolver through the tunnel.
func TestDNSSplitBlacklist(t *testing.T) {
	v := compileDNSView(t, cases["awg-blacklist-corpus"])
	var local, vpn bool
	for _, s := range v.DNS.Servers {
		switch s.Tag {
		case "local-dns":
			local = s.Server == "192.168.1.1" && s.Detour == "" && s.Type == "udp"
		case "vpn-dns":
			vpn = s.Server == awgExit.DNS[0].String() && s.Detour == "vpn"
		}
	}
	if !local || !vpn {
		t.Fatalf("servers %+v: want local-dns on the LAN resolver (no detour) and vpn-dns through the exit", v.DNS.Servers)
	}
	if v.DNS.Final != "vpn-dns" {
		t.Errorf("unlisted names must use the VPN resolver, final = %q", v.DNS.Final)
	}
	if len(v.DNS.Rules) != 1 || v.DNS.Rules[0].Server != "local-dns" || !slices.Equal(v.DNS.Rules[0].RuleSet, []string{DNSSetTag}) {
		t.Errorf("dns rules %+v, want rule_set %s -> local-dns", v.DNS.Rules, DNSSetTag)
	}
	if v.DNS.Rules[0].Strategy != "ipv4_only" {
		t.Errorf("bypassed names must get A records only (the physical network may lack IPv6): %q", v.DNS.Rules[0].Strategy)
	}
	// Wildcard addresses are learned from the answers passing the data plane (FR-013a).
	if !v.DNS.ReverseMapping {
		t.Error("reverse_mapping off: wildcard rules would match only sniffed names")
	}
}

func TestDNSRuleSetHasNamesOnly(t *testing.T) {
	files, err := RuleSetFiles(corpusPlan(rules.Blacklist, true))
	if err != nil {
		t.Fatal(err)
	}
	rs := readRuleSet(t, files, DNSSetTag+".json")
	var domains, suffixes []string
	for _, r := range rs.Rules {
		if len(r.IPCIDR)+len(r.ProcessPathRegex) > 0 {
			// ip_cidr in a DNS rule matches answers, not names; process rules would see the
			// Windows DNS client, not the application.
			t.Errorf("DNS rule-set carries non-name items: %+v", r)
		}
		domains = append(domains, r.Domain...)
		suffixes = append(suffixes, r.DomainSuffix...)
	}
	if !slices.Equal(domains, []string{"mybank.example"}) || !slices.Contains(suffixes, ".mybank.example") {
		t.Errorf("domains %v suffixes %v", domains, suffixes)
	}
}

func TestDNSWithoutLocalResolver(t *testing.T) {
	// No resolver found on the physical network: everything uses the VPN resolver (no leak).
	in := cases["awg-blacklist-corpus"]
	in.LocalDNS = nil
	v := compileDNSView(t, in)
	if len(v.DNS.Rules) != 0 || v.DNS.Final != "vpn-dns" {
		t.Errorf("dns %+v", v.DNS)
	}
	for _, s := range v.DNS.Servers {
		if s.Tag == "local-dns" {
			t.Error("local-dns declared without a local resolver")
		}
	}
}

func TestDNSModeOffUnchanged(t *testing.T) {
	v := compileDNSView(t, Input{Exit: awgExit, Plan: policy.Plan{AllowLocalNetwork: true}, LocalDNS: lanDNS})
	if len(v.DNS.Servers) != 1 || len(v.DNS.Rules) != 0 || v.DNS.ReverseMapping {
		t.Errorf("mode off must keep the single VPN resolver: %+v", v.DNS)
	}
}
