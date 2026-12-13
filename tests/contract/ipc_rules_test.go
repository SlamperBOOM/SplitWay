package contract

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"splitway/internal/ipc"
	"splitway/internal/policy"
	"splitway/internal/profile"
	"splitway/internal/rules"
)

func TestIPCRulesImportCommaDomains(t *testing.T) {
	r, pol, changes := policyRouter(t)
	before := changes.Load()
	for _, step := range []struct {
		mode, text string
		count      int
	}{
		{"append", "foo.example, bar.example, , bad host", 2},
		{"replace", "new.example, , , bad host", 1},
	} {
		var result struct {
			Added  int               `json:"added"`
			Errors []json.RawMessage `json:"errors"`
		}
		err := dispatchPolicy(t, r, "rules.import", ipc.RulesImportParams{ListID: pol.ListID, Content: step.text, Mode: step.mode}, &result)
		if err != nil || result.Added != step.count || len(result.Errors) != 1 {
			t.Fatalf("%s result %+v, %v", step.mode, result, err)
		}
		var position struct{ Line, Entry int }
		if err := json.Unmarshal(result.Errors[0], &position); err != nil || position.Line != 1 || position.Entry != 4 {
			t.Fatalf("%s position %+v, %v", step.mode, position, err)
		}
		var list rules.List
		if err := dispatchPolicy(t, r, "rules.list.get", ipc.IDParams{ID: pol.ListID}, &list); err != nil || len(list.Rules) != step.count {
			t.Fatalf("%s saved list %+v, %v", step.mode, list, err)
		}
	}
	if got := changes.Load(); got != before+2 {
		t.Fatalf("received %d notifications, want 2", got-before)
	}
}

func TestIPCRulesImportExport(t *testing.T) {
	c, def, changes := policyClient(t)
	var pol policy.Policy
	if err := call(t, c, "policy.get", ipc.IDParams{ID: def.ID}, &pol); err != nil {
		t.Fatal(err)
	}
	before := changes.Load()

	text := "# banking\nmybank.example\n*.mybank.example   # api too\n10.20.0.0/33\napp:Games\\game.exe\n203.0.113.7\nMyBank.Example\n"
	var res rules.ImportResult
	if err := call(t, c, "rules.import", map[string]any{"listId": pol.ListID, "content": text, "mode": "append"}, &res); err != nil {
		t.Fatal(err)
	}
	if res.Added != 3 || res.Skipped != 1 || len(res.Errors) != 2 || res.Errors[0].Line != 4 || res.Errors[1].Line != 5 {
		t.Fatalf("import result %+v", res)
	}
	if changes.Load() == before {
		t.Error("import did not notify the session")
	}

	var out struct {
		Content string `json:"content"`
	}
	if err := call(t, c, "rules.export", map[string]any{"listId": pol.ListID}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Content, "*.mybank.example # api too") || !strings.Contains(out.Content, "203.0.113.7") {
		t.Fatalf("export %q", out.Content)
	}

	// Replace with the export of the whitelist (empty): the blacklist becomes empty.
	if err := call(t, c, "rules.import", map[string]any{"listId": pol.ListID, "content": "", "mode": "replace"}, &res); err != nil {
		t.Fatal(err)
	}
	var l rules.List
	if err := call(t, c, "rules.list.get", ipc.IDParams{ID: pol.ListID}, &l); err != nil || len(l.Rules) != 0 {
		t.Fatalf("after replace %+v %v", l, err)
	}
	if res.Errors == nil {
		t.Error("errors must be [] not null")
	}

	wantCode(t, call(t, c, "rules.import", map[string]any{"listId": pol.ListID, "content": "a.example", "mode": "merge"}, nil), ipc.CodeBadRequest)
	wantCode(t, call(t, c, "rules.import", map[string]any{"content": "a.example", "mode": "append"}, nil), ipc.CodeBadRequest)
	wantCode(t, call(t, c, "rules.import", map[string]any{"listId": "nope", "content": "a.example", "mode": "append"}, nil), ipc.CodeNotFound)
	wantCode(t, call(t, c, "rules.export", map[string]any{"listId": "nope"}, nil), ipc.CodeNotFound)
	wantCode(t, call(t, c, "rules.export", map[string]any{"listId": "x", "format": "csv"}, nil), ipc.CodeBadRequest)
}

func TestIPCRulesExplain(t *testing.T) {
	var got rules.Target
	r := ipc.NewRouter()
	ipc.RegisterExplain(r, func(_ context.Context, profileID string, tg rules.Target) (policy.Explanation, error) {
		if profileID != "known" {
			return policy.Explanation{}, profile.ErrNotFound
		}
		got = tg
		rule := rules.Rule{Kind: rules.Domain, Value: "bank.example"}
		return policy.Explanation{Action: rules.Bypass, MatchedRule: &rule, ResolvedIPs: []netip.Addr{netip.MustParseAddr("203.0.113.7")}, SharedIPWarning: "shared"}, nil
	})
	name := fmt.Sprintf(`\\.\pipe\Splitway-contract-explain-%d`, time.Now().UnixNano())
	l, err := ipc.Listen(name)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go ipc.NewServer(r).Serve(ctx, l) //nolint:errcheck
	c, err := ipc.Dial(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	var e policy.Explanation
	if err := call(t, c, "rules.explain", map[string]any{"profileId": "known", "target": map[string]string{"kind": "domain", "value": "Bank.Example."}}, &e); err != nil {
		t.Fatal(err)
	}
	if got.Domain != "bank.example" || e.Action != rules.Bypass || e.MatchedRule == nil || len(e.ResolvedIPs) != 1 || e.SharedIPWarning == "" {
		t.Fatalf("target %+v, explanation %+v", got, e)
	}
	// A pasted link is checked by its host; a link to an address is checked as that address.
	if err := call(t, c, "rules.explain", map[string]any{"profileId": "known", "target": map[string]string{"kind": "domain", "value": "https://WWW.Bank.Example/login?next=/"}}, &e); err != nil || got.Domain != "www.bank.example" || e.Target != "www.bank.example" {
		t.Fatalf("link target %+v, explanation %+v, %v", got, e, err)
	}
	if err := call(t, c, "rules.explain", map[string]any{"profileId": "known", "target": map[string]string{"kind": "domain", "value": "http://[2001:db8::7]:8080/"}}, &e); err != nil || got.IP != netip.MustParseAddr("2001:db8::7") || e.Target != "2001:db8::7" {
		t.Fatalf("address link target %+v, explanation %+v, %v", got, e, err)
	}
	if err := call(t, c, "rules.explain", map[string]any{"profileId": "known", "target": map[string]string{"kind": "app", "value": "C:/Games/Game/game.exe"}}, &e); err != nil || got.App != `C:\Games\Game\game.exe` {
		t.Fatalf("app target %+v %v", got, err)
	}
	if err := call(t, c, "rules.explain", map[string]any{"profileId": "known", "target": map[string]string{"kind": "ip", "value": "198.51.100.9"}}, &e); err != nil || got.IP != netip.MustParseAddr("198.51.100.9") {
		t.Fatalf("ip target %+v %v", got, err)
	}
	wantCode(t, call(t, c, "rules.explain", map[string]any{"profileId": "nope", "target": map[string]string{"kind": "ip", "value": "198.51.100.9"}}, nil), ipc.CodeNotFound)
	wantCode(t, call(t, c, "rules.explain", map[string]any{"profileId": "known", "target": map[string]string{"kind": "ip", "value": "not-an-ip"}}, nil), ipc.CodeRuleInvalid)
	wantCode(t, call(t, c, "rules.explain", map[string]any{"profileId": "known", "target": map[string]string{"kind": "cidr", "value": "10.0.0.0/8"}}, nil), ipc.CodeBadRequest)
	wantCode(t, call(t, c, "rules.explain", map[string]any{"profileId": "known"}, nil), ipc.CodeBadRequest)
}

func TestIPCRulesConcurrentSnapshots(t *testing.T) {
	r, pol, changes := policyRouter(t)
	// Versionless documents from older versions start with an empty list.
	seed := rules.List{ID: pol.ListID, Rules: []rules.Rule{
		{Kind: rules.Domain, Value: "api.example.org"},
		{Kind: rules.Domain, Value: "other.example", Comment: "example.org"},
	}}
	var snapshot rules.List
	if err := dispatchPolicy(t, r, "rules.list.save", seed, &snapshot); err != nil {
		t.Fatal(err)
	}
	before := changes.Load()
	results := make(chan error, 2)
	start := make(chan struct{})
	for i := range 2 {
		go func() {
			edit := snapshot
			edit.Rules = []rules.Rule{snapshot.Rules[i]}
			<-start
			results <- dispatchPolicy(t, r, "rules.list.save", edit, nil)
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a == nil {
		a, b = b, a
	}
	if a == nil || b != nil || changes.Load() != before+1 {
		t.Fatalf("want exactly one winner, got %v/%v", a, b)
	}
	wantCode(t, a, "RULE_LIST_CHANGED")
	// The losing client must reload before deleting the remaining rule.
	var current rules.List
	if err := dispatchPolicy(t, r, "rules.list.get", ipc.IDParams{ID: pol.ListID}, &current); err != nil || len(current.Rules) != 1 {
		t.Fatalf("reload: %v", err)
	}
	current.Rules = nil
	if err := dispatchPolicy(t, r, "rules.list.save", current, nil); err != nil {
		t.Fatal(err)
	}
	wantCode(t, dispatchPolicy(t, r, "rules.list.save", snapshot, nil), "RULE_LIST_CHANGED")
	wantCode(t, dispatchPolicy(t, r, "rules.list.save", seed, nil), "RULE_LIST_CHANGED")
	wantCode(t, dispatchPolicy(t, r, "rules.import", ipc.RulesImportParams{
		ListID: pol.ListID, Version: &snapshot.Version, Mode: "replace", Content: "stale.example",
	}, nil), ipc.CodeRuleListChanged)
}
