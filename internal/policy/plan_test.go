package policy

import (
	"net/netip"
	"slices"
	"testing"

	"customvpnclient/internal/rules"
)

func TestBuildPlanBlacklist(t *testing.T) {
	pol := New("p", "n", "bl", "wl")
	pol.Mode = rules.Blacklist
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
	if p.Mode != rules.Blacklist || !p.AllowLocalNetwork || p.RuleCount != len(list) {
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
	pol := New("p", "n", "bl", "wl")
	pol.AllowLocalNetwork = false
	p := BuildPlan(pol, []rules.Rule{{Kind: rules.IP, Value: "203.0.113.7"}}, nil)
	if p.Mode != rules.Off || p.AllowLocalNetwork || len(p.Prefixes) != 0 || p.RuleCount != 0 {
		t.Fatalf("mode off must carry no rules: %+v", p)
	}
}
