package contract

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"splitway/internal/ipc"
	"splitway/internal/policy"
	"splitway/internal/rules"
	"splitway/internal/store"
)

// policyClient serves the policy handlers over a temp store with one blacklist policy "Default";
// inUse names the profiles that use any policy; changes counts change callbacks.
func policyClient(t *testing.T, inUse ...string) (*ipc.Client, policy.Policy, *atomic.Int32) {
	t.Helper()
	repo := &policy.Repo{Store: store.New(t.TempDir()), InUse: func(string) ([]string, error) { return inUse, nil }}
	pol, err := repo.SavePolicy(policy.Policy{Name: "Default", Mode: rules.Blacklist})
	if err != nil {
		t.Fatal(err)
	}
	var changes atomic.Int32
	r := ipc.NewRouter()
	ipc.RegisterPolicy(r, repo, func() { changes.Add(1) })
	name := fmt.Sprintf(`\\.\pipe\Splitway-contract-policy-%d`, time.Now().UnixNano())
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
	return c, pol, &changes
}

func call(t *testing.T, c *ipc.Client, method string, params, result any) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.Call(ctx, method, params, result)
}

func TestIPCPolicyMethods(t *testing.T) {
	c, def, changes := policyClient(t)

	var ps []policy.Policy
	if err := call(t, c, "policy.list", nil, &ps); err != nil || len(ps) != 1 || ps[0] != def {
		t.Fatalf("policy.list %v, %v", ps, err)
	}
	var pol policy.Policy
	if err := call(t, c, "policy.get", ipc.IDParams{ID: def.ID}, &pol); err != nil || pol != def {
		t.Fatalf("policy.get %+v, %v", pol, err)
	}

	// Edit the policy's list; rules are normalized.
	var l rules.List
	if err := call(t, c, "rules.list.get", ipc.IDParams{ID: pol.ListID}, &l); err != nil || l.Name != "Default" {
		t.Fatalf("list %+v, %v", l, err)
	}
	l.Rules = []rules.Rule{{Kind: rules.Domain, Value: "MyBank.Example."}, {Kind: rules.CIDR, Value: "10.20.3.4/16"}, {Kind: rules.App, Value: `C:/Games/Game/game.exe`}}
	var saved rules.List
	if err := call(t, c, "rules.list.save", l, &saved); err != nil {
		t.Fatal(err)
	}
	want := []rules.Rule{{Kind: rules.Domain, Value: "mybank.example"}, {Kind: rules.CIDR, Value: "10.20.0.0/16"}, {Kind: rules.App, Value: `C:\Games\Game\game.exe`}}
	for i := range want {
		if saved.Rules[i] != want[i] {
			t.Errorf("rule %d saved as %+v, want normalized %+v", i, saved.Rules[i], want[i])
		}
	}
	// Switching the type keeps the list and its rules (US1 scenario 5); renaming renames the list.
	if err := call(t, c, "policy.save", ipc.PolicySaveParams{ID: pol.ID, Name: "Banks", Mode: rules.Whitelist}, &pol); err != nil || pol.Mode != rules.Whitelist || pol.ListID != def.ListID {
		t.Fatalf("policy.save %+v, %v", pol, err)
	}
	if err := call(t, c, "rules.list.get", ipc.IDParams{ID: pol.ListID}, &l); err != nil || len(l.Rules) != 3 || l.Name != "Banks" {
		t.Fatalf("list after type switch and rename %+v, %v", l, err)
	}
	if n := changes.Load(); n != 2 {
		t.Errorf("change callback ran %d times, want 2 (list save, policy save)", n)
	}

	// Create makes the policy's own empty list; a listId in the request is ignored.
	var work policy.Policy
	if err := call(t, c, "policy.save", map[string]any{"name": "Work", "mode": "blacklist"}, &work); err != nil || work.ID == "" || work.ListID == "" || work.ListID == def.ListID {
		t.Fatalf("create policy %+v, %v", work, err)
	}
	wantCode(t, call(t, c, "policy.save", map[string]any{"name": "Work", "mode": "blacklist", "listId": def.ListID}, nil), ipc.CodeBadRequest)
	if err := call(t, c, "policy.delete", ipc.IDParams{ID: work.ID}, nil); err != nil {
		t.Fatal(err)
	}
	wantCode(t, call(t, c, "rules.list.get", ipc.IDParams{ID: work.ListID}, nil), ipc.CodeNotFound) // deleted with its policy
	wantCode(t, call(t, c, "policy.get", ipc.IDParams{ID: work.ID}, nil), ipc.CodeNotFound)
}

func TestIPCPolicyErrors(t *testing.T) {
	c, pol, changes := policyClient(t, "Home — Amsterdam", "Provider NL — Amsterdam")
	id := pol.ID
	l := rules.List{ID: pol.ListID, Name: "Default"}

	for name, tc := range map[string]struct {
		method string
		params any
		code   string
	}{
		"unknown method":     {"policy.rename", ipc.IDParams{ID: id}, ipc.CodeBadRequest},
		"unknown field":      {"policy.get", map[string]any{"id": id, "extra": 1}, ipc.CodeBadRequest},
		"wrong type":         {"policy.get", map[string]any{"id": 7}, ipc.CodeBadRequest},
		"missing id":         {"rules.list.get", map[string]any{}, ipc.CodeBadRequest},
		"unknown policy":     {"policy.get", ipc.IDParams{ID: "nope"}, ipc.CodeNotFound},
		"save unknown id":    {"policy.save", ipc.PolicySaveParams{ID: "nope", Name: "x", Mode: rules.Blacklist}, ipc.CodeNotFound},
		"bad mode":           {"policy.save", map[string]any{"id": id, "name": "Default", "mode": "split"}, ipc.CodeBadRequest},
		"mode off":           {"policy.save", map[string]any{"name": "x", "mode": "off"}, ipc.CodeBadRequest},
		"old shape":          {"policy.save", map[string]any{"name": "x", "mode": "blacklist", "blacklistListId": l.ID}, ipc.CodeBadRequest},
		"invalid rule":       {"rules.list.save", rules.List{ID: l.ID, Name: l.Name, Rules: []rules.Rule{{Kind: rules.CIDR, Value: "0.0.0.0/0"}}}, ipc.CodeRuleInvalid},
		"unknown kind":       {"rules.list.save", rules.List{ID: l.ID, Name: l.Name, Rules: []rules.Rule{{Kind: "url", Value: "x"}}}, ipc.CodeRuleInvalid},
		"duplicate rule":     {"rules.list.save", rules.List{ID: l.ID, Name: l.Name, Rules: []rules.Rule{{Kind: rules.IP, Value: "192.0.2.1"}, {Kind: rules.IP, Value: "192.0.2.1"}}}, ipc.CodeRuleInvalid},
		"rule unknown field": {"rules.list.save", map[string]any{"id": l.ID, "name": l.Name, "rules": []any{map[string]any{"kind": "ip", "value": "192.0.2.1", "action": "bypass"}}}, ipc.CodeBadRequest},
		"list without id":    {"rules.list.save", rules.List{Name: "loose"}, ipc.CodeBadRequest},
		"list unknown id":    {"rules.list.save", rules.List{ID: "nope", Name: "x"}, ipc.CodeNotFound},
		"comment too long":   {"rules.list.save", rules.List{ID: l.ID, Name: l.Name, Rules: []rules.Rule{{Kind: rules.IP, Value: "192.0.2.1", Comment: string(make([]byte, 201))}}}, ipc.CodeRuleInvalid},
		"rules wrong type":   {"rules.list.save", map[string]any{"id": l.ID, "name": l.Name, "rules": "ip 192.0.2.1"}, ipc.CodeBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			wantCode(t, call(t, c, tc.method, tc.params, nil), tc.code)
		})
	}
	// 004 FR-005: a used policy is refused with the names of its profiles.
	err := call(t, c, "policy.delete", ipc.IDParams{ID: id}, nil)
	wantCode(t, err, ipc.CodeBadRequest)
	if err == nil || !strings.Contains(err.Error(), "the policy is used by: Home — Amsterdam, Provider NL — Amsterdam") {
		t.Errorf("refusal %v", err)
	}
	if n := changes.Load(); n != 0 {
		t.Errorf("failed saves ran the change callback %d times", n)
	}
	// The stored list is unchanged by the rejected saves.
	var got rules.List
	if err := call(t, c, "rules.list.get", ipc.IDParams{ID: l.ID}, &got); err != nil || len(got.Rules) != 0 {
		b, _ := json.Marshal(got)
		t.Errorf("list after rejected saves: %s, %v", b, err)
	}
}
