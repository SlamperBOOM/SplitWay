package policy

import (
	"testing"

	"customvpnclient/internal/rules"
	"customvpnclient/internal/store"
)

func TestPolicyValidate(t *testing.T) {
	ok := New("p1", "Default", "bl", "wl")
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	if ok.Mode != rules.Off || !ok.AllowLocalNetwork {
		t.Fatalf("defaults: %+v", ok)
	}
	for name, p := range map[string]Policy{
		"empty name":     {ID: "p", Name: "", Mode: rules.Off, BlacklistListID: "b", WhitelistListID: "w"},
		"bad mode":       {ID: "p", Name: "n", Mode: "split", BlacklistListID: "b", WhitelistListID: "w"},
		"missing list":   {ID: "p", Name: "n", Mode: rules.Off, BlacklistListID: "b"},
		"same list both": {ID: "p", Name: "n", Mode: rules.Off, BlacklistListID: "x", WhitelistListID: "x"},
	} {
		if err := p.Validate(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestActiveList(t *testing.T) {
	p := New("p", "n", "bl", "wl")
	for mode, want := range map[rules.Mode]string{rules.Off: "", rules.Blacklist: "bl", rules.Whitelist: "wl"} {
		p.Mode = mode
		if got := p.ActiveListID(); got != want {
			t.Errorf("%s: %q, want %q", mode, got, want)
		}
	}
}

// FR-010: switching mode keeps both lists and their rules.
func TestModeSwitchKeepsLists(t *testing.T) {
	r := &Repo{Store: store.New(t.TempDir())}
	id, err := r.EnsureDefault()
	if err != nil {
		t.Fatal(err)
	}
	p, _ := r.Get(id)
	for _, lid := range []string{p.BlacklistListID, p.WhitelistListID} {
		l, _ := r.GetList(lid)
		l.Rules = []rules.Rule{{Kind: rules.Domain, Value: lid + ".example"}}
		if _, err := r.SaveList(l); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []rules.Mode{rules.Whitelist, rules.Blacklist, rules.Off, rules.Whitelist} {
		p.Mode = m
		if _, err := r.SavePolicy(p); err != nil {
			t.Fatal(err)
		}
		for _, lid := range []string{p.BlacklistListID, p.WhitelistListID} {
			if l, err := r.GetList(lid); err != nil || len(l.Rules) != 1 {
				t.Fatalf("after switching to %s list %s = %+v, %v", m, lid, l, err)
			}
		}
	}
}

// An empty whitelist plans no tunneled target: everything goes direct (the session warns).
func TestEmptyWhitelistPlansNothing(t *testing.T) {
	p := New("p", "n", "bl", "wl")
	p.Mode = rules.Whitelist
	plan := BuildPlan(p, nil, nil)
	if plan.Mode != rules.Whitelist || plan.RuleCount != 0 || len(plan.Prefixes)+len(plan.Apps)+len(plan.Domains)+len(plan.Suffixes) != 0 {
		t.Fatalf("empty whitelist plan %+v", plan)
	}
}
