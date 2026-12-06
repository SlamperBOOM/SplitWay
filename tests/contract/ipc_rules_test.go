package contract

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"customvpnclient/internal/ipc"
	"customvpnclient/internal/policy"
	"customvpnclient/internal/profile"
	"customvpnclient/internal/rules"
)

func TestIPCRulesImportExport(t *testing.T) {
	c, id, changes := policyClient(t, false)
	var pol policy.Policy
	if err := call(t, c, "policy.get", ipc.IDParams{ID: id}, &pol); err != nil {
		t.Fatal(err)
	}
	before := changes.Load()

	text := "# banking\nmybank.example\n*.mybank.example   # api too\n10.20.0.0/33\napp:Games\\game.exe\n203.0.113.7\nMyBank.Example\n"
	var res rules.ImportResult
	if err := call(t, c, "rules.import", map[string]any{"listId": pol.BlacklistListID, "content": text, "mode": "append"}, &res); err != nil {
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
	if err := call(t, c, "rules.export", map[string]any{"listId": pol.BlacklistListID}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Content, "*.mybank.example # api too") || !strings.Contains(out.Content, "203.0.113.7") {
		t.Fatalf("export %q", out.Content)
	}

	// Replace with the export of the whitelist (empty): the blacklist becomes empty.
	if err := call(t, c, "rules.import", map[string]any{"listId": pol.BlacklistListID, "content": "", "mode": "replace"}, &res); err != nil {
		t.Fatal(err)
	}
	var l rules.List
	if err := call(t, c, "rules.list.get", ipc.IDParams{ID: pol.BlacklistListID}, &l); err != nil || len(l.Rules) != 0 {
		t.Fatalf("after replace %+v %v", l, err)
	}
	if res.Errors == nil {
		t.Error("errors must be [] not null")
	}

	wantCode(t, call(t, c, "rules.import", map[string]any{"listId": pol.BlacklistListID, "content": "a.example", "mode": "merge"}, nil), ipc.CodeBadRequest)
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
	name := fmt.Sprintf(`\\.\pipe\CustomVPNClient-contract-explain-%d`, time.Now().UnixNano())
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
