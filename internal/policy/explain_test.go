package policy

import (
	"context"
	"net/netip"
	"strings"
	"testing"

	"customvpnclient/internal/rules"
)

func addrs(s ...string) []netip.Addr {
	var out []netip.Addr
	for _, a := range s {
		out = append(out, netip.MustParseAddr(a))
	}
	return out
}

func TestExplain(t *testing.T) {
	list := []rules.Rule{
		{Kind: rules.Domain, Value: "bank.example"},
		{Kind: rules.CIDR, Value: "198.51.100.0/24"},
		{Kind: rules.App, Value: `C:\Games\Game\game.exe`},
	}
	res := rules.Resolutions{
		"bank.example": addrs("203.0.113.7"),
		"news.example": addrs("203.0.113.7", "203.0.113.8"), // shares bank.example's address
		"shop.example": addrs("198.51.100.20"),
		"solo.example": addrs("192.0.2.50"),
	}
	bl := New("p", "P", "b", "w")
	bl.Mode = rules.Blacklist
	wl := bl
	wl.Mode = rules.Whitelist

	for _, tc := range []struct {
		name    string
		pol     Policy
		target  rules.Target
		action  rules.Action
		rule    string // matched rule value, "" for none
		ips     int
		warning string // substring, "" for no warning
	}{
		{"listed domain, blacklist", bl, rules.Target{Domain: "bank.example"}, rules.Bypass, "bank.example", 1, "news.example"},
		{"listed domain, whitelist", wl, rules.Target{Domain: "Bank.Example."}, rules.Tunnel, "bank.example", 1, "news.example"},
		{"unlisted domain sharing a listed address follows the rule", bl, rules.Target{Domain: "news.example"}, rules.Bypass, "bank.example", 2, "bank.example"},
		{"domain inside a listed CIDR", bl, rules.Target{Domain: "shop.example"}, rules.Bypass, "198.51.100.0/24", 1, ""},
		{"unlisted domain", bl, rules.Target{Domain: "solo.example"}, rules.Tunnel, "", 1, ""},
		{"unresolved domain", wl, rules.Target{Domain: "unknown.example"}, rules.Bypass, "", 0, ""},
		{"ip in CIDR", wl, rules.Target{IP: netip.MustParseAddr("198.51.100.9")}, rules.Tunnel, "198.51.100.0/24", 0, ""},
		{"app subfolder helper", bl, rules.Target{App: `C:\Games\Game\bin\helper.exe`}, rules.Bypass, `C:\Games\Game\game.exe`, 0, ""},
		{"mode off tunnels everything", New("p", "P", "b", "w"), rules.Target{Domain: "bank.example"}, rules.Tunnel, "", 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := Explain(tc.pol, list, tc.target, res)
			got := ""
			if e.MatchedRule != nil {
				got = e.MatchedRule.Value
			}
			if e.Action != tc.action || got != tc.rule || len(e.ResolvedIPs) != tc.ips {
				t.Fatalf("got %s rule %q ips %v, want %s rule %q ips %d", e.Action, got, e.ResolvedIPs, tc.action, tc.rule, tc.ips)
			}
			if tc.warning == "" && e.SharedIPWarning != "" || !strings.Contains(e.SharedIPWarning, tc.warning) {
				t.Fatalf("warning %q, want containing %q", e.SharedIPWarning, tc.warning)
			}
		})
	}
}

// The explainer resolves the target and listed domains the snapshot lacks, without touching the
// shared resolver's entries (they belong to the running session).
func TestExplainerLooksUpMissing(t *testing.T) {
	lookups := map[string][]netip.Addr{
		"bank.example": addrs("203.0.113.7"),
		"news.example": addrs("203.0.113.7"),
	}
	shared := &Resolver{Lookup: func(_ context.Context, h string) ([]netip.Addr, error) { return lookups[h], nil }}
	pol := New("p", "P", "b", "w")
	pol.Mode = rules.Whitelist
	x := &Explainer{
		PolicyOf: func(string) (Policy, error) { return pol, nil },
		Lists: func(string) (rules.List, error) {
			return rules.List{ID: "w", Rules: []rules.Rule{{Kind: rules.Domain, Value: "bank.example"}}}, nil
		},
		Resolver: shared,
	}
	e, err := x.Explain(context.Background(), "profile", rules.Target{Domain: "news.example"})
	if err != nil {
		t.Fatal(err)
	}
	if e.Action != rules.Tunnel || e.MatchedRule == nil || e.MatchedRule.Value != "bank.example" || !strings.Contains(e.SharedIPWarning, "bank.example") {
		t.Fatalf("explanation %+v", e)
	}
	if len(shared.Snapshot()) != 0 {
		t.Fatal("explain changed the session's resolver entries")
	}
}
