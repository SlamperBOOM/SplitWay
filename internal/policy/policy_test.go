package policy

import (
	"strings"
	"testing"

	"splitway/internal/rules"
)

func TestPolicyValidate(t *testing.T) {
	for _, m := range []rules.Mode{rules.Blacklist, rules.Whitelist} {
		if err := (Policy{ID: "p", Name: "Banks", Mode: m, ListID: "l"}).Validate(); err != nil {
			t.Fatalf("%s: %v", m, err)
		}
	}
	for name, tc := range map[string]struct {
		p   Policy
		msg string
	}{
		"empty name": {Policy{Name: " ", Mode: rules.Blacklist, ListID: "l"}, "policy name must be 1-64 characters"},
		"long name":  {Policy{Name: strings.Repeat("я", 65), Mode: rules.Blacklist, ListID: "l"}, "policy name must be 1-64 characters"},
		"mode off":   {Policy{Name: "n", Mode: rules.Off, ListID: "l"}, `policy mode must be "blacklist" or "whitelist"`},
		"empty mode": {Policy{Name: "n", ListID: "l"}, `policy mode must be "blacklist" or "whitelist"`},
		"bad mode":   {Policy{Name: "n", Mode: "split", ListID: "l"}, `policy mode must be "blacklist" or "whitelist"`},
		"no list":    {Policy{Name: "n", Mode: rules.Whitelist}, "policy needs a rule list"},
	} {
		if err := tc.p.Validate(); err == nil || err.Error() != tc.msg {
			t.Errorf("%s: %v, want %q", name, err, tc.msg)
		}
	}
}

func TestNoneAndActiveList(t *testing.T) {
	if None.Mode != rules.Off || None.ID != "" || None.ActiveListID() != "" {
		t.Fatalf("None = %+v", None)
	}
	if got := (Policy{ID: "p", Name: "n", Mode: rules.Whitelist, ListID: "l"}).ActiveListID(); got != "l" {
		t.Fatalf("ActiveListID = %q", got)
	}
}

// An empty whitelist plans no tunneled target: everything goes direct (the session warns).
func TestEmptyWhitelistPlansNothing(t *testing.T) {
	plan := BuildPlan(Policy{ID: "p", Name: "n", Mode: rules.Whitelist, ListID: "l"}, nil, nil)
	if plan.Mode != rules.Whitelist || plan.RuleCount != 0 || len(plan.Prefixes)+len(plan.Apps)+len(plan.Domains)+len(plan.Suffixes) != 0 {
		t.Fatalf("empty whitelist plan %+v", plan)
	}
}
