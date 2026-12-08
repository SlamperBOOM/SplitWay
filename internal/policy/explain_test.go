package policy

import (
	"context"
	"net/netip"
	"strings"
	"testing"

	"splitway/internal/rules"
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
	bl := Policy{ID: "p", Name: "P", Mode: rules.Blacklist, ListID: "l"}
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
		{"no policy tunnels everything", None, rules.Target{Domain: "bank.example"}, rules.Tunnel, "", 1, ""},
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
	pol := Policy{ID: "p", Name: "P", Mode: rules.Whitelist, ListID: "w"}
	x := &Explainer{
		PolicyOf: func(string) (Policy, bool, error) { return pol, true, nil },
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

// FR-012 and 004 US2: local addresses go directly under any policy, except what a whitelist names.
func TestExplainLocalNetwork(t *testing.T) {
	lan := netip.MustParseAddr("192.168.1.10")
	res := rules.Resolutions{"nas.lan": addrs("192.168.1.20"), "mixed.example": addrs("192.168.1.30", "203.0.113.9")}
	wl := Policy{ID: "w", Name: "W", Mode: rules.Whitelist, ListID: "l"}
	bl := Policy{ID: "b", Name: "B", Mode: rules.Blacklist, ListID: "l"}
	named := []rules.Rule{{Kind: rules.CIDR, Value: "192.168.1.0/24"}}
	for _, tc := range []struct {
		name   string
		pol    Policy
		list   []rules.Rule
		target rules.Target
		action rules.Action
		rule   bool
	}{
		{"no policy, public address", None, nil, rules.Target{IP: netip.MustParseAddr("203.0.113.5")}, rules.Tunnel, false},
		{"no policy, LAN address", None, nil, rules.Target{IP: lan}, rules.Bypass, false},
		{"no policy, LAN name", None, nil, rules.Target{Domain: "nas.lan"}, rules.Bypass, false},
		{"no policy, name with a public address too", None, nil, rules.Target{Domain: "mixed.example"}, rules.Tunnel, false},
		{"blacklist, LAN address", bl, nil, rules.Target{IP: lan}, rules.Bypass, false},
		{"whitelist without the range, LAN address", wl, nil, rules.Target{IP: lan}, rules.Bypass, false},
		{"whitelist naming the range", wl, named, rules.Target{IP: lan}, rules.Tunnel, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := Explain(tc.pol, tc.list, tc.target, res)
			if e.Action != tc.action || (e.MatchedRule != nil) != tc.rule {
				t.Fatalf("got %s rule %v", e.Action, e.MatchedRule)
			}
		})
	}
}

// A profile without a policy, or on a policy that no longer exists, is explained as "no policy".
func TestExplainerNoPolicy(t *testing.T) {
	x := &Explainer{
		PolicyOf: func(string) (Policy, bool, error) { return None, false, nil },
		Lists:    func(string) (rules.List, error) { t.Fatal("no list to read"); return rules.List{}, nil },
		Resolver: &Resolver{},
	}
	e, err := x.Explain(context.Background(), "profile", rules.Target{IP: netip.MustParseAddr("192.168.1.10")})
	if err != nil || e.Action != rules.Bypass {
		t.Fatalf("got %+v, %v", e, err)
	}
}
