package contract

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"customvpnclient/internal/ipc"
	"customvpnclient/internal/policy"
	"customvpnclient/internal/rules"
	"customvpnclient/internal/store"
)

const presetFile = "# id: test-direct\n# name: Test sites\n# description: For the contract test\n# mode: blacklist\n# version: 2026-12-01\n# source: test\n"

// presetClient serves policy.* and rules.presets.* over a fresh store and a catalog holding one
// embedded preset of n rules, with updates stored in dir.
func presetClient(t *testing.T, n int) (*ipc.Client, policy.Policy, string, *atomic.Int32) {
	t.Helper()
	repo := &policy.Repo{Store: store.New(t.TempDir()), InUse: func(string) (bool, error) { return false, nil }}
	id, err := repo.EnsureDefault()
	if err != nil {
		t.Fatal(err)
	}
	pol, _ := repo.Get(id)
	var b strings.Builder
	b.WriteString(presetFile)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "site%d.example\n", i)
	}
	dir := t.TempDir()
	cat := &rules.Catalog{Embedded: fstest.MapFS{"test-direct.txt": {Data: []byte(b.String())}}, Dir: dir}
	var changes atomic.Int32
	r := ipc.NewRouter()
	ipc.RegisterPolicy(r, repo, func() { changes.Add(1) })
	ipc.RegisterPresets(r, cat, repo, func() { changes.Add(1) })
	name := fmt.Sprintf(`\\.\pipe\CustomVPNClient-contract-presets-%d`, time.Now().UnixNano())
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
	return c, pol, dir, &changes
}

func TestIPCPresetsListApply(t *testing.T) {
	c, pol, _, changes := presetClient(t, 3)
	var list []ipc.PresetInfo
	if err := call(t, c, "rules.presets.list", nil, &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "test-direct" || list[0].Name != "Test sites" || list[0].Description != "For the contract test" ||
		list[0].Mode != rules.Blacklist || list[0].Version != "2026-12-01" || list[0].RuleCount != 3 {
		t.Fatalf("list %+v", list)
	}

	// A user rule that the preset also has stays the user's.
	if err := call(t, c, "rules.list.save", rules.List{ID: pol.BlacklistListID, Name: "Blacklist", Rules: []rules.Rule{{Kind: rules.Domain, Value: "site1.example", Comment: "mine"}}}, nil); err != nil {
		t.Fatal(err)
	}
	before := changes.Load()
	var res ipc.PresetApplyResult
	if err := call(t, c, "rules.presets.apply", ipc.PresetApplyParams{ListID: pol.BlacklistListID, PresetID: "test-direct"}, &res); err != nil {
		t.Fatal(err)
	}
	if res.Added != 2 || res.Skipped != 1 || len(res.List.Rules) != 3 || res.List.Rules[0].Source != "" || res.List.Rules[1].Source != "test-direct" {
		t.Fatalf("apply %+v", res)
	}
	if changes.Load() == before {
		t.Error("apply did not notify the session (policy.applied)")
	}
	// Applying again replaces the preset's rules: still three.
	if err := call(t, c, "rules.presets.apply", ipc.PresetApplyParams{ListID: pol.BlacklistListID, PresetID: "test-direct"}, &res); err != nil || len(res.List.Rules) != 3 {
		t.Fatalf("re-apply %+v %v", res.List.Rules, err)
	}
	var stored rules.List
	if err := call(t, c, "rules.list.get", ipc.IDParams{ID: pol.BlacklistListID}, &stored); err != nil || stored.Rules[2].Source != "test-direct" {
		t.Fatalf("stored %+v %v", stored, err)
	}

	wantCode(t, call(t, c, "rules.presets.apply", ipc.PresetApplyParams{ListID: pol.BlacklistListID, PresetID: "nope"}, nil), ipc.CodeNotFound)
	wantCode(t, call(t, c, "rules.presets.apply", ipc.PresetApplyParams{ListID: "nope", PresetID: "test-direct"}, nil), ipc.CodeNotFound)
	wantCode(t, call(t, c, "rules.presets.apply", map[string]any{"listId": pol.BlacklistListID}, nil), ipc.CodeBadRequest)
}

func TestIPCPresetsOverLimit(t *testing.T) {
	c, pol, _, _ := presetClient(t, rules.MaxListRules)
	if err := call(t, c, "rules.list.save", rules.List{ID: pol.BlacklistListID, Name: "Blacklist", Rules: []rules.Rule{{Kind: rules.Domain, Value: "mine.example"}}}, nil); err != nil {
		t.Fatal(err)
	}
	wantCode(t, call(t, c, "rules.presets.apply", ipc.PresetApplyParams{ListID: pol.BlacklistListID, PresetID: "test-direct"}, nil), ipc.CodeRuleInvalid)
	var l rules.List
	if err := call(t, c, "rules.list.get", ipc.IDParams{ID: pol.BlacklistListID}, &l); err != nil || len(l.Rules) != 1 {
		t.Fatalf("over the limit changed the list: %d rules, %v", len(l.Rules), err)
	}
}

func TestIPCPresetsUpdate(t *testing.T) {
	c, _, dir, _ := presetClient(t, 1)
	newer := strings.Replace(presetFile, "2026-12-01", "2026-12-20", 1) + "new.example\n"
	var res ipc.PresetUpdateResult
	if err := call(t, c, "rules.presets.update", ipc.PresetUpdateParams{PresetID: "test-direct", Content: newer}, &res); err != nil || res.Version != "2026-12-20" {
		t.Fatalf("update %+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "test-direct.txt")); err != nil {
		t.Fatalf("update not stored: %v", err)
	}
	var list []ipc.PresetInfo
	if err := call(t, c, "rules.presets.list", nil, &list); err != nil || list[0].Version != "2026-12-20" || list[0].RuleCount != 1 {
		t.Fatalf("after update %+v %v", list, err)
	}
	// Not newer than the stored version, an invalid line, another preset's id, or an unknown preset.
	wantCode(t, call(t, c, "rules.presets.update", ipc.PresetUpdateParams{PresetID: "test-direct", Content: newer}, nil), ipc.CodePresetInvalid)
	bad := strings.Replace(presetFile, "2026-12-01", "2026-12-30", 1) + "not a rule line\n"
	wantCode(t, call(t, c, "rules.presets.update", ipc.PresetUpdateParams{PresetID: "test-direct", Content: bad}, nil), ipc.CodePresetInvalid)
	other := strings.Replace(strings.Replace(presetFile, "2026-12-01", "2026-12-30", 1), "test-direct", "other", 1)
	wantCode(t, call(t, c, "rules.presets.update", ipc.PresetUpdateParams{PresetID: "test-direct", Content: other}, nil), ipc.CodePresetInvalid)
	wantCode(t, call(t, c, "rules.presets.update", ipc.PresetUpdateParams{PresetID: "nope", Content: newer}, nil), ipc.CodeNotFound)
}
