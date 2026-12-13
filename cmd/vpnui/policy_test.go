package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"splitway/internal/ipc"
	"splitway/internal/policy"
	"splitway/internal/profile"
	"splitway/internal/rules"
	"splitway/internal/store"
)

// policyVPN is a VPN bridge connected to the real policy and profile handlers over a temp store.
func policyVPN(t *testing.T) (*VPN, *profile.Repo) {
	t.Helper()
	dir := t.TempDir()
	st := store.New(dir)
	pols := &policy.Repo{Store: st}
	profiles := &profile.Repo{Store: st, Secrets: &store.Secrets{Dir: filepath.Join(dir, "secrets"), P: plainProtector{}},
		PolicyExists: func(id string) bool { _, err := pols.Get(id); return err == nil }}
	pols.InUse = func(id string) ([]string, error) {
		ps, err := profiles.List()
		var names []string
		for _, p := range ps {
			if p.PolicyID == id {
				names = append(names, p.Name)
			}
		}
		return names, err
	}
	r := ipc.NewRouter()
	ipc.RegisterPolicy(r, pols, func() {})
	ipc.RegisterProfile(r, profiles, func() {})
	name := fmt.Sprintf(`\\.\pipe\Splitway-vpnui-%s-%d`, t.Name(), time.Now().UnixNano())
	l, err := ipc.Listen(name)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go ipc.NewServer(r).Serve(ctx, l) //nolint:errcheck
	c, err := ipc.Dial(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return &VPN{c: c}, profiles
}

type plainProtector struct{}

func (plainProtector) Protect(b []byte) ([]byte, error)   { return b, nil }
func (plainProtector) Unprotect(b []byte) ([]byte, error) { return b, nil }

// 004 D10: the GUI creates a policy with a type, clears a profile's policy, and deletes policies.
func TestPolicyBridge(t *testing.T) {
	v, profiles := policyVPN(t)
	pol, err := v.CreatePolicy("Banks", rules.Whitelist)
	if err != nil || pol.ID == "" || pol.ListID == "" || pol.Mode != rules.Whitelist {
		t.Fatalf("created %+v, %v", pol, err)
	}
	if l, err := v.GetRuleList(pol.ListID); err != nil || l.Name != "Banks" {
		t.Fatalf("list %+v, %v", l, err)
	}

	b, err := os.ReadFile(filepath.Join("..", "..", "tests", "testdata", "profiles", "valid", "awg-basic.conf"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if rest, ok := strings.CutPrefix(s, "# expect: "); ok {
		_, s, _ = strings.Cut(rest, "\n")
	}
	p, err := profiles.Import(s, "Home.conf")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := v.SetProfilePolicy(p.ID, pol.ID); err != nil || got.PolicyID != pol.ID {
		t.Fatalf("set: %+v, %v", got, err)
	}
	if err := v.DeletePolicy(pol.ID); err == nil || !strings.Contains(err.Error(), "the policy is used by: Home") {
		t.Fatalf("delete of a used policy: %v", err)
	}
	if got, err := v.SetProfilePolicy(p.ID, ""); err != nil || got.PolicyID != "" {
		t.Fatalf("clear: %+v, %v", got, err)
	}
	if err := v.DeletePolicy(pol.ID); err != nil {
		t.Fatal(err)
	}
	if ps, err := v.ListPolicies(); err != nil || len(ps) != 0 {
		t.Fatalf("policies after delete %+v, %v", ps, err)
	}
}

func TestNormalizeRulePreview(t *testing.T) {
	v := &VPN{}
	for _, tc := range []struct {
		kind        rules.Kind
		input, want string
	}{
		{rules.Domain, "Example.ORG.", "example.org"},
		{rules.DomainWildcard, "*.Example.Org", "*.example.org"},
		{rules.CIDR, "192.0.2.27/24", "192.0.2.0/24"},
		{rules.IP, "2001:0db8:0::1", "2001:db8::1"},
	} {
		got := v.NormalizeRule(rules.Rule{Kind: tc.kind, Value: tc.input})
		if got == nil || got.Kind != tc.kind || got.Value != tc.want {
			t.Errorf("%s preview: %v", tc.input, got)
		}
	}
	if v.NormalizeRule(rules.Rule{Kind: rules.CIDR, Value: "0.0.0.0/0"}) != nil {
		t.Fatal("offered an invalid CIDR")
	}
}
