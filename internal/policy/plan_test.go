package policy

import (
	"net/netip"
	"slices"
	"testing"

	"splitway/internal/rules"
)

func TestBuildPlanBlacklist(t *testing.T) {
	pol := Policy{ID: "p", Name: "n", Mode: rules.Blacklist, ListID: "l"}
	list := []rules.Rule{
		{Kind: rules.App, Value: `C:\Games\Game\game.exe`},
		{Kind: rules.IP, Value: "203.0.113.7"},
		{Kind: rules.CIDR, Value: "10.0.0.0/8"},
		{Kind: rules.CIDR, Value: "10.20.0.0/16"}, // inside 10/8: merged away
		{Kind: rules.CIDR, Value: "2001:db8::/32"},
		{Kind: rules.Domain, Value: "mybank.example"},
		{Kind: rules.DomainWildcard, Value: "*.mybank.example"},
	}
	res := rules.Resolutions{
		"mybank.example":   {netip.MustParseAddr("198.51.100.10")},
		"*.mybank.example": {netip.MustParseAddr("198.51.100.20")},
		"other.example":    {netip.MustParseAddr("192.0.2.1")}, // not a rule: ignored
	}
	p := BuildPlan(pol, list, res)
	if p.Mode != rules.Blacklist || p.RuleCount != len(list) {
		t.Fatalf("plan header %+v", p)
	}
	wantPrefixes := []string{"10.0.0.0/8", "198.51.100.10/32", "198.51.100.20/32", "203.0.113.7/32", "2001:db8::/32"}
	var got []string
	for _, pr := range p.Prefixes {
		got = append(got, pr.String())
	}
	if !slices.Equal(got, wantPrefixes) {
		t.Errorf("prefixes %v, want %v", got, wantPrefixes)
	}
	if !slices.Equal(p.Apps, []string{`C:\Games\Game\game.exe`}) {
		t.Errorf("apps %v", p.Apps)
	}
	if !slices.Equal(p.Domains, []string{"mybank.example"}) || !slices.Equal(p.Suffixes, []string{".mybank.example"}) {
		t.Errorf("domains %v, suffixes %v", p.Domains, p.Suffixes)
	}
}

func TestBuildPlanOffIgnoresList(t *testing.T) {
	p := BuildPlan(None, []rules.Rule{{Kind: rules.IP, Value: "203.0.113.7"}}, nil)
	if p.Mode != rules.Off || len(p.Prefixes) != 0 || p.RuleCount != 0 {
		t.Fatalf("mode off must carry no rules: %+v", p)
	}
}

func TestMandatoryRanges(t *testing.T) {
	p := Plan{Mode: rules.Whitelist, Prefixes: []netip.Prefix{netip.MustParsePrefix("10.44.0.0/16")}}
	must, err := p.Mandatory([]netip.Addr{netip.MustParseAddr("fd00::2"), netip.MustParseAddr("10.5.0.1")}, []netip.Prefix{netip.MustParsePrefix("10.8.0.3/24")})
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"10.44.1.1", "fd00::2", "10.5.0.1", "10.8.0.2"} {
		if !slices.ContainsFunc(must, func(p netip.Prefix) bool { return p.Contains(netip.MustParseAddr(target)) }) {
			t.Error(target)
		}
	}
}
