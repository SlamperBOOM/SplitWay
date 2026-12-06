package rules

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestNormalizeValid(t *testing.T) {
	cases := []struct {
		in   Rule
		want string
	}{
		{Rule{Kind: Domain, Value: "Example.COM."}, "example.com"},
		{Rule{Kind: Domain, Value: "a-b.c1.example"}, "a-b.c1.example"},
		{Rule{Kind: Domain, Value: "localhost"}, "localhost"},
		{Rule{Kind: Domain, Value: "xn--d1acufc.xn--p1ai"}, "xn--d1acufc.xn--p1ai"},
		{Rule{Kind: DomainWildcard, Value: "*.Example.com"}, "*.example.com"},
		{Rule{Kind: IP, Value: "203.0.113.7"}, "203.0.113.7"},
		{Rule{Kind: IP, Value: "2001:DB8:0:0::1"}, "2001:db8::1"},
		{Rule{Kind: IP, Value: "::ffff:192.0.2.1"}, "192.0.2.1"},
		{Rule{Kind: CIDR, Value: "10.1.2.3/8"}, "10.0.0.0/8"},
		{Rule{Kind: CIDR, Value: "2001:db8::1/32"}, "2001:db8::/32"},
		{Rule{Kind: CIDR, Value: "192.0.2.1/32"}, "192.0.2.1/32"},
		{Rule{Kind: App, Value: `C:\Program Files\Game\game.exe`}, `C:\Program Files\Game\game.exe`},
		{Rule{Kind: App, Value: `c:/tools/../bin/App.EXE`}, `c:\bin\App.EXE`},
		{Rule{Kind: App, Value: `\\server\share\tool.exe`}, `\\server\share\tool.exe`},
		{Rule{Kind: App, Value: ` "C:\Users\u\AppData\Roaming\Spotify\SpotifyLauncher.exe" `}, `C:\Users\u\AppData\Roaming\Spotify\SpotifyLauncher.exe`},
	}
	for _, tc := range cases {
		got, err := Normalize(tc.in)
		if err != nil {
			t.Errorf("%s %q: %v", tc.in.Kind, tc.in.Value, err)
			continue
		}
		if got.Value != tc.want {
			t.Errorf("%s %q = %q, want %q", tc.in.Kind, tc.in.Value, got.Value, tc.want)
		}
	}
}

func TestNormalizeInvalid(t *testing.T) {
	long := strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 63) + ".com"
	cases := []struct {
		in   Rule
		want string
	}{
		{Rule{Kind: Domain, Value: "*.example.com"}, `wildcard must start with "*."`},
		{Rule{Kind: Domain, Value: "ex*ample.com"}, `wildcard must start with "*."`},
		{Rule{Kind: Domain, Value: "-bad.example"}, "invalid hostname"},
		{Rule{Kind: Domain, Value: "bad_.example"}, "invalid hostname"},
		{Rule{Kind: Domain, Value: "a..b"}, "invalid hostname"},
		{Rule{Kind: Domain, Value: ""}, "invalid hostname"},
		{Rule{Kind: Domain, Value: long}, "hostname too long"},
		{Rule{Kind: Domain, Value: strings.Repeat("x", 64) + ".com"}, "label too long"},
		{Rule{Kind: Domain, Value: "пример.рф"}, "non-ASCII hostname"},
		{Rule{Kind: Domain, Value: "10.0.0.1"}, "is an IP address"},
		{Rule{Kind: DomainWildcard, Value: "example.com"}, `wildcard must start with "*."`},
		{Rule{Kind: DomainWildcard, Value: "*example.com"}, `wildcard must start with "*."`},
		{Rule{Kind: DomainWildcard, Value: "*.*.example.com"}, "invalid hostname"},
		{Rule{Kind: DomainWildcard, Value: "*."}, "invalid hostname"},
		{Rule{Kind: IP, Value: "300.1.1.1"}, "invalid IP address"},
		{Rule{Kind: IP, Value: "fe80::1%eth0"}, "invalid IP address"},
		{Rule{Kind: IP, Value: "10.0.0.0/8"}, "invalid IP address"},
		{Rule{Kind: CIDR, Value: "10.0.0.0/33"}, "invalid CIDR prefix"},
		{Rule{Kind: CIDR, Value: "2001:db8::/129"}, "invalid CIDR prefix"},
		{Rule{Kind: CIDR, Value: "10.0.0.0"}, "invalid CIDR prefix"},
		{Rule{Kind: CIDR, Value: "0.0.0.0/0"}, "/0 is rejected"},
		{Rule{Kind: CIDR, Value: "::/0"}, "/0 is rejected"},
		{Rule{Kind: App, Value: `game.exe`}, "relative path not allowed"},
		{Rule{Kind: App, Value: `Games\game.exe`}, "relative path not allowed"},
		{Rule{Kind: App, Value: `C:\Games\game.bat`}, `must end with ".exe"`},
		{Rule{Kind: App, Value: `C:\Games\`}, `must end with ".exe"`},
		{Rule{Kind: "port", Value: "80"}, "unknown rule kind"},
		{Rule{Kind: Domain, Value: "ok.example", Comment: strings.Repeat("c", 201)}, "comment longer than 200"},
	}
	for _, tc := range cases {
		_, err := Normalize(tc.in)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s %q: err = %v, want %q", tc.in.Kind, tc.in.Value, err, tc.want)
		}
	}
}

func TestEqualAfterNormalization(t *testing.T) {
	a, _ := Normalize(Rule{Kind: App, Value: `C:\Games\Game.exe`})
	b, _ := Normalize(Rule{Kind: App, Value: `c:/games/game.EXE`})
	if a.Key() != b.Key() {
		t.Fatalf("app paths differ only in case/separators: %q vs %q", a.Key(), b.Key())
	}
	c, _ := Normalize(Rule{Kind: CIDR, Value: "10.9.9.9/8"})
	d, _ := Normalize(Rule{Kind: CIDR, Value: "10.0.0.0/8"})
	if c.Key() != d.Key() {
		t.Fatal("CIDRs with different host bits should be equal")
	}
}

func TestListValidate(t *testing.T) {
	l := List{ID: "x", Name: "L", Rules: []Rule{{Kind: Domain, Value: "a.example"}, {Kind: Domain, Value: "A.example."}}}
	if err := l.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate accepted: %v", err)
	}
	l.Rules = make([]Rule, MaxRules+1)
	for i := range l.Rules {
		l.Rules[i] = Rule{Kind: IP, Value: "10.0.0.1"}
	}
	if err := l.Validate(); err == nil || !strings.Contains(err.Error(), "5000") {
		t.Fatalf("oversized list accepted: %v", err)
	}
	l.Rules, l.Name = nil, ""
	if err := l.Validate(); err == nil {
		t.Fatal("empty name accepted")
	}
	l.Name = "ok"
	if err := l.Validate(); err != nil {
		t.Fatalf("empty list rejected: %v", err)
	}
}

// T045: a preset rule carries its preset id in Source; it is not part of the rule's identity.
func TestRuleSource(t *testing.T) {
	b, err := json.Marshal(Rule{Kind: Domain, Value: "example.com"})
	if err != nil || strings.Contains(string(b), "source") {
		t.Fatalf("user rule JSON %s, %v", b, err)
	}
	b, _ = json.Marshal(Rule{Kind: Domain, Value: "example.com", Source: "ru-direct"})
	var back Rule
	if err := json.Unmarshal(b, &back); err != nil || back.Source != "ru-direct" {
		t.Fatalf("round trip %s -> %+v, %v", b, back, err)
	}
	if (Rule{Kind: Domain, Value: "example.com", Source: "ru-direct"}).Key() != (Rule{Kind: Domain, Value: "example.com"}).Key() {
		t.Fatal("Key depends on Source")
	}
	n, err := Normalize(Rule{Kind: Domain, Value: "Example.com", Source: "ru-direct"})
	if err != nil || n.Source != "ru-direct" {
		t.Fatalf("Normalize dropped Source: %+v, %v", n, err)
	}
	if _, err := Normalize(Rule{Kind: Domain, Value: "example.com", Source: "Bad Id!"}); err == nil {
		t.Fatal("invalid source accepted")
	}
	// Own rules have their limit; preset rules count only against the whole-list limit (plan D5).
	l := List{Name: "x"}
	for i := 0; i < MaxRules; i++ {
		l.Rules = append(l.Rules, Rule{Kind: Domain, Value: fmt.Sprintf("u%d.example", i)})
	}
	l.Rules = append(l.Rules, Rule{Kind: Domain, Value: "p.example", Source: "ru-direct"})
	if err := l.Validate(); err != nil {
		t.Fatalf("5000 own rules and a preset rule: %v", err)
	}
	if err := (List{Name: "x", Rules: append(l.Rules, Rule{Kind: Domain, Value: "u-extra.example"})}).Validate(); err == nil {
		t.Fatal("5001 own rules accepted")
	}
	for i := len(l.Rules); i <= MaxListRules; i++ {
		l.Rules = append(l.Rules, Rule{Kind: Domain, Value: fmt.Sprintf("p%d.example", i), Source: "ru-direct"})
	}
	if err := l.Validate(); err == nil {
		t.Fatalf("%d rules with presets accepted", len(l.Rules))
	}
}
