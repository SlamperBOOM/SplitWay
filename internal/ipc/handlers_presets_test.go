package ipc

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"splitway/internal/policy"
	"splitway/internal/rules"
	"splitway/internal/store"
)

func TestPresetPreviewConfirmation(t *testing.T) {
	repo := &policy.Repo{Store: store.New(t.TempDir())}
	head := "# id: demo\n# name: Demo\n# mode: blacklist\n# source: test\n# version: "
	cat := &rules.Catalog{Embedded: fstest.MapFS{"demo.txt": {Data: []byte(head + "1\nold.example\n")}}, Dir: t.TempDir()}
	router := NewRouter()
	notifications := 0
	RegisterPresets(router, cat, repo, func() { notifications++ })
	call := func(method string, p any) Response {
		t.Helper()
		params, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		frame, err := json.Marshal(Request{V: ProtocolVersion, ID: "test", Method: "rules.presets." + method, Params: params})
		if err != nil {
			t.Fatal(err)
		}
		return router.Dispatch(t.Context(), frame)
	}
	ok := func(method string, p any) any {
		t.Helper()
		response := call(method, p)
		if response.Error != nil {
			t.Fatalf("%s: %v", method, response.Error)
		}
		return response.Result
	}
	lists := make([]rules.List, 0, 2)
	for _, name := range []string{"First", "Second"} {
		pol, err := repo.SavePolicy(policy.Policy{Name: name, Mode: rules.Blacklist})
		if err != nil {
			t.Fatal(err)
		}
		initial := rules.List{ID: pol.ListID, Rules: []rules.Rule{
			{Kind: rules.Domain, Value: "mine.example"},
			{Kind: rules.Domain, Value: "other.example", Source: "other"},
		}}
		if _, err := repo.SaveList(initial); err != nil {
			t.Fatal(err)
		}
		lists = append(lists, ok("apply", PresetApplyParams{ListID: pol.ListID, PresetID: "demo"}).(PresetApplyResult).List)
	}
	assertList := func(want rules.List) {
		t.Helper()
		got, err := repo.GetList(want.ID)
		if err != nil || !slices.Equal(got.Rules, want.Rules) {
			t.Fatalf("list = %+v want %+v (%v)", got, want, err)
		}
	}
	ok("update", PresetUpdateParams{PresetID: "demo", Content: head + "2\nnew.example\nmine.example\n"})
	first := PresetApplyParams{ListID: lists[0].ID, PresetID: "demo"}
	second := PresetApplyParams{ListID: lists[1].ID, PresetID: "demo"}
	preview := ok("preview", first).(PresetPreview)
	if !preview.Changed || preview.Version != "2" || preview.Added != 1 || preview.Removed != 1 || preview.Skipped != 1 {
		t.Fatalf("preview = %+v", preview)
	}
	assertList(lists[0])
	assertList(lists[1])
	if notifications != 2 {
		t.Fatal("preview or catalog write notified the session")
	}
	first.Revision = preview.Revision
	ok("update", PresetUpdateParams{PresetID: "demo", Content: head + "3\nnew.example\nmine.example\n"})
	if response := call("apply", first); response.Error == nil || response.Error.Code != CodePresetStale {
		t.Fatalf("catalog: %+v", response)
	}
	first.Revision = ok("preview", first).(PresetPreview).Revision
	edit := lists[0]
	edit.Rules = slices.Clone(edit.Rules)
	edit.Rules[0].Comment = "local comment"
	if _, err := repo.SaveList(edit); err != nil {
		t.Fatal(err)
	}
	if response := call("apply", first); response.Error == nil || response.Error.Code != CodePresetStale {
		t.Fatalf("list: %+v", response)
	}
	first.Revision = ok("preview", first).(PresetPreview).Revision
	got := ok("apply", first).(PresetApplyResult).List
	if len(got.Rules) != 3 || got.Rules[0] != edit.Rules[0] || got.Rules[1] != edit.Rules[1] ||
		got.Rules[2].Source != "demo" || !strings.EqualFold(got.Rules[2].Value, "new.example") {
		t.Fatalf("unexpected applied rules: %+v", got.Rules)
	}
	assertList(lists[1])
	if ok("preview", first).(PresetPreview).Changed || !ok("preview", second).(PresetPreview).Changed {
		t.Fatal("second policy should still offer the update")
	}
	second.Revision = ok("preview", second).(PresetPreview).Revision
	ok("apply", second)
	if ok("preview", second).(PresetPreview).Changed {
		t.Fatal("second policy still offers update")
	}

	ok("update", PresetUpdateParams{PresetID: "demo", Content: head + "4\nnext.example\n"})
	batch := PresetBatchParams{PresetID: "demo"}
	previewAll := ok("previewAll", batch).(PresetBatchPreview)
	if previewAll.Version != "4" || len(previewAll.Policies) != 2 {
		t.Fatalf("batch preview = %+v", previewAll)
	}
	oldA, err := repo.GetList(first.ListID)
	if err != nil {
		t.Fatal(err)
	}
	oldB, err := repo.GetList(second.ListID)
	if err != nil {
		t.Fatal(err)
	}
	oldB.Rules = append(oldB.Rules, rules.Rule{Kind: rules.Domain, Value: "batch-local.example"})
	if _, err := repo.SaveList(oldB); err != nil {
		t.Fatal(err)
	}
	batch.Revision = previewAll.Revision
	if response := call("applyAll", batch); response.Error == nil || response.Error.Code != CodePresetStale {
		t.Fatalf("stale batch: %+v", response)
	}
	assertList(oldA)
	assertList(oldB)
	before := notifications
	batch.Revision = ok("previewAll", PresetBatchParams{PresetID: batch.PresetID}).(PresetBatchPreview).Revision
	ok("applyAll", batch)
	for _, list := range []rules.List{oldA, oldB} {
		list.Rules = slices.DeleteFunc(slices.Clone(list.Rules), func(rule rules.Rule) bool { return rule.Source == "demo" })
		list.Rules = append(list.Rules, rules.Rule{Kind: rules.Domain, Value: "next.example", Source: "demo"})
		assertList(list)
	}
	if notifications != before+1 {
		t.Fatalf("batch application sent %d notifications, want 1", notifications-before)
	}
}
