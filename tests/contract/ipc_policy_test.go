package contract

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"customvpnclient/internal/ipc"
	"customvpnclient/internal/policy"
	"customvpnclient/internal/rules"
	"customvpnclient/internal/store"
)

// policyClient serves the policy handlers over a temp store; changes counts change callbacks.
func policyClient(t *testing.T, inUse bool) (*ipc.Client, string, *atomic.Int32) {
	t.Helper()
	repo := &policy.Repo{Store: store.New(t.TempDir()), InUse: func(string) (bool, error) { return inUse, nil }}
	id, err := repo.EnsureDefault()
	if err != nil {
		t.Fatal(err)
	}
	var changes atomic.Int32
	r := ipc.NewRouter()
	ipc.RegisterPolicy(r, repo, func() { changes.Add(1) })
	name := fmt.Sprintf(`\\.\pipe\CustomVPNClient-contract-policy-%d`, time.Now().UnixNano())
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
	return c, id, &changes
}

func call(t *testing.T, c *ipc.Client, method string, params, result any) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.Call(ctx, method, params, result)
}

func TestIPCPolicyMethods(t *testing.T) {
	c, id, changes := policyClient(t, false)

	var ps []policy.Policy
	if err := call(t, c, "policy.list", nil, &ps); err != nil || len(ps) != 1 || ps[0].ID != id {
		t.Fatalf("policy.list %v, %v", ps, err)
	}
	var pol policy.Policy
	if err := call(t, c, "policy.get", ipc.IDParams{ID: id}, &pol); err != nil || pol.Mode != rules.Off {
		t.Fatalf("policy.get %+v, %v", pol, err)
	}

	// Edit the blacklist and switch to blacklist mode; the whitelist stays (FR-010).
	var bl rules.List
	if err := call(t, c, "rules.list.get", ipc.IDParams{ID: pol.BlacklistListID}, &bl); err != nil {
		t.Fatal(err)
	}
	bl.Rules = []rules.Rule{{Kind: rules.Domain, Value: "MyBank.Example."}, {Kind: rules.CIDR, Value: "10.20.3.4/16"}, {Kind: rules.App, Value: `C:/Games/Game/game.exe`}}
	var saved rules.List
	if err := call(t, c, "rules.list.save", bl, &saved); err != nil {
		t.Fatal(err)
	}
	want := []rules.Rule{{Kind: rules.Domain, Value: "mybank.example"}, {Kind: rules.CIDR, Value: "10.20.0.0/16"}, {Kind: rules.App, Value: `C:\Games\Game\game.exe`}}
	for i := range want {
		if saved.Rules[i] != want[i] {
			t.Errorf("rule %d saved as %+v, want normalized %+v", i, saved.Rules[i], want[i])
		}
	}
	pol.Mode = rules.Blacklist
	if err := call(t, c, "policy.save", pol, &pol); err != nil || pol.Mode != rules.Blacklist {
		t.Fatalf("policy.save %+v, %v", pol, err)
	}
	var wl rules.List
	if err := call(t, c, "rules.list.get", ipc.IDParams{ID: pol.WhitelistListID}, &wl); err != nil {
		t.Fatalf("whitelist lost after mode switch: %v", err)
	}
	if n := changes.Load(); n != 2 {
		t.Errorf("change callback ran %d times, want 2 (list save, policy save)", n)
	}

	// A new policy needs existing lists; created with fresh lists it gets an ID.
	var newBL, newWL rules.List
	if err := call(t, c, "rules.list.save", rules.List{Name: "Work blacklist"}, &newBL); err != nil || newBL.ID == "" {
		t.Fatalf("create list %+v, %v", newBL, err)
	}
	_ = call(t, c, "rules.list.save", rules.List{Name: "Work whitelist"}, &newWL)
	var work policy.Policy
	if err := call(t, c, "policy.save", policy.New("", "Work", newBL.ID, newWL.ID), &work); err != nil || work.ID == "" {
		t.Fatalf("create policy %+v, %v", work, err)
	}
	if err := call(t, c, "policy.delete", ipc.IDParams{ID: work.ID}, nil); err != nil {
		t.Fatal(err)
	}
	wantCode(t, call(t, c, "rules.list.get", ipc.IDParams{ID: newBL.ID}, nil), ipc.CodeNotFound) // deleted with its policy
	wantCode(t, call(t, c, "policy.get", ipc.IDParams{ID: work.ID}, nil), ipc.CodeNotFound)
}

func TestIPCPolicyErrors(t *testing.T) {
	c, id, changes := policyClient(t, true)
	var pol policy.Policy
	if err := call(t, c, "policy.get", ipc.IDParams{ID: id}, &pol); err != nil {
		t.Fatal(err)
	}
	bl := rules.List{ID: pol.BlacklistListID, Name: "Default blacklist"}

	for name, tc := range map[string]struct {
		method string
		params any
		code   string
	}{
		"unknown method":       {"policy.rename", ipc.IDParams{ID: id}, ipc.CodeBadRequest},
		"unknown field":        {"policy.get", map[string]any{"id": id, "extra": 1}, ipc.CodeBadRequest},
		"wrong type":           {"policy.get", map[string]any{"id": 7}, ipc.CodeBadRequest},
		"missing id":           {"rules.list.get", map[string]any{}, ipc.CodeBadRequest},
		"unknown policy":       {"policy.get", ipc.IDParams{ID: "nope"}, ipc.CodeNotFound},
		"bad mode":             {"policy.save", map[string]any{"id": id, "name": "Default", "mode": "split", "blacklistListId": pol.BlacklistListID, "whitelistListId": pol.WhitelistListID}, ipc.CodeBadRequest},
		"missing list":         {"policy.save", policy.New(id, "Default", pol.BlacklistListID, "missing"), ipc.CodeBadRequest},
		"policy in use":        {"policy.delete", ipc.IDParams{ID: id}, ipc.CodeBadRequest},
		"invalid rule":         {"rules.list.save", rules.List{ID: bl.ID, Name: bl.Name, Rules: []rules.Rule{{Kind: rules.CIDR, Value: "0.0.0.0/0"}}}, ipc.CodeRuleInvalid},
		"unknown kind":         {"rules.list.save", rules.List{ID: bl.ID, Name: bl.Name, Rules: []rules.Rule{{Kind: "url", Value: "x"}}}, ipc.CodeRuleInvalid},
		"duplicate rule":       {"rules.list.save", rules.List{ID: bl.ID, Name: bl.Name, Rules: []rules.Rule{{Kind: rules.IP, Value: "192.0.2.1"}, {Kind: rules.IP, Value: "192.0.2.1"}}}, ipc.CodeRuleInvalid},
		"rule unknown field":   {"rules.list.save", map[string]any{"id": bl.ID, "name": bl.Name, "rules": []any{map[string]any{"kind": "ip", "value": "192.0.2.1", "action": "bypass"}}}, ipc.CodeBadRequest},
		"list name empty":      {"rules.list.save", rules.List{ID: bl.ID, Name: " "}, ipc.CodeBadRequest},
		"list unknown id":      {"rules.list.save", rules.List{ID: "nope", Name: "x"}, ipc.CodeNotFound},
		"comment too long":     {"rules.list.save", rules.List{ID: bl.ID, Name: bl.Name, Rules: []rules.Rule{{Kind: rules.IP, Value: "192.0.2.1", Comment: string(make([]byte, 201))}}}, ipc.CodeRuleInvalid},
		"rules wrong type":     {"rules.list.save", map[string]any{"id": bl.ID, "name": bl.Name, "rules": "ip 192.0.2.1"}, ipc.CodeBadRequest},
		"policy save no lists": {"policy.save", map[string]any{"name": "x", "mode": "off"}, ipc.CodeBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			wantCode(t, call(t, c, tc.method, tc.params, nil), tc.code)
		})
	}
	if n := changes.Load(); n != 0 {
		t.Errorf("failed saves ran the change callback %d times", n)
	}
	// The stored list is unchanged by the rejected saves.
	var got rules.List
	if err := call(t, c, "rules.list.get", ipc.IDParams{ID: bl.ID}, &got); err != nil || len(got.Rules) != 0 {
		b, _ := json.Marshal(got)
		t.Errorf("list after rejected saves: %s, %v", b, err)
	}
}
