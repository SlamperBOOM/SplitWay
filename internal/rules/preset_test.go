package rules

import (
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"customvpnclient/rules/presets"
)

const presetHead = "# id: test-direct\n# name: Test sites\n# name-ru: Тестовые сайты\n# description: Sites for the test\n# mode: blacklist\n# version: 2026-12-01\n# source: hand-written for the test\n"

func TestParsePreset(t *testing.T) {
	p, err := ParsePreset(presetHead + "# a comment\n\nexample.com # Example\n*.example.org\n203.0.113.0/24\nexample.com\n")
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "test-direct" || p.Name != "Test sites" || p.NameRU != "Тестовые сайты" || p.Description != "Sites for the test" ||
		p.Mode != Blacklist || p.Version != "2026-12-01" || p.Source != "hand-written for the test" {
		t.Fatalf("header %+v", p)
	}
	if len(p.Rules) != 3 || p.Rules[0] != (Rule{Kind: Domain, Value: "example.com", Comment: "Example", Source: "test-direct"}) {
		t.Fatalf("rules %+v (duplicates are dropped, Source is set)", p.Rules)
	}
	for _, field := range []string{"id", "name", "mode", "version", "source"} {
		var b strings.Builder
		for _, line := range strings.SplitAfter(presetHead, "\n") {
			if !strings.HasPrefix(line, "# "+field+":") {
				b.WriteString(line)
			}
		}
		if _, err := ParsePreset(b.String() + "example.com\n"); err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("without %s: %v", field, err)
		}
	}
	for name, head := range map[string]string{
		"bad id":      strings.Replace(presetHead, "test-direct", "Test Direct", 1),
		"bad mode":    strings.Replace(presetHead, "mode: blacklist", "mode: off", 1),
		"bad version": strings.Replace(presetHead, "2026-12-01", "1 Dec 2026", 1),
	} {
		if _, err := ParsePreset(head + "example.com\n"); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	_, err = ParsePreset(presetHead + "example.com\nnot a rule here\n")
	if err == nil || !strings.Contains(err.Error(), "line 9") {
		t.Fatalf("invalid line: %v, want the line number 9", err)
	}
}

func TestApplyPreset(t *testing.T) {
	p, err := ParsePreset(presetHead + "a.example\nb.example\nc.example\n")
	if err != nil {
		t.Fatal(err)
	}
	user := []Rule{{Kind: Domain, Value: "b.example", Comment: "mine"}, {Kind: Domain, Value: "user.example"}}
	old := Rule{Kind: Domain, Value: "gone.example", Source: "test-direct"}
	other := Rule{Kind: Domain, Value: "c.example", Source: "other-preset"}
	l := List{ID: "l1", Name: "List", Rules: append(append([]Rule{}, user...), old, other)}
	before := fmt.Sprint(l.Rules)

	got, res, err := ApplyPreset(l, p)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(l.Rules) != before {
		t.Fatal("ApplyPreset changed its input")
	}
	want := []Rule{user[0], user[1], other, {Kind: Domain, Value: "a.example", Source: "test-direct"}}
	if fmt.Sprint(got.Rules) != fmt.Sprint(want) {
		t.Fatalf("rules %+v\nwant %+v", got.Rules, want)
	}
	if res.Added != 1 || res.Skipped != 2 || res.Removed != 1 {
		t.Fatalf("result %+v", res)
	}
	// Applying again replaces, it does not add twice.
	again, _, err := ApplyPreset(got, p)
	if err != nil || fmt.Sprint(again.Rules) != fmt.Sprint(want) {
		t.Fatalf("re-apply: %+v, %v", again.Rules, err)
	}

	full := List{Name: "Full"}
	for i := 0; i < MaxListRules-1; i++ {
		full.Rules = append(full.Rules, Rule{Kind: Domain, Value: fmt.Sprintf("u%d.example", i), Source: "other-preset"})
	}
	if got, _, err := ApplyPreset(full, p); err == nil || !strings.Contains(err.Error(), "20000") || len(got.Rules) != len(full.Rules) {
		t.Fatalf("over the limit: %v", err)
	}
}

func TestRemovePreset(t *testing.T) {
	l := List{Rules: []Rule{{Kind: Domain, Value: "a.example", Source: "x"}, {Kind: Domain, Value: "b.example"}}}
	if got := RemovePreset(l, "x"); len(got.Rules) != 1 || got.Rules[0].Value != "b.example" || len(l.Rules) != 2 {
		t.Fatalf("%+v", got.Rules)
	}
}

func TestEmbeddedPresets(t *testing.T) {
	files, err := fs.Glob(presets.Files, "*.txt")
	if err != nil || len(files) == 0 {
		t.Fatalf("no embedded presets: %v", err)
	}
	for _, f := range files {
		b, _ := presets.Files.ReadFile(f)
		p, err := ParsePreset(string(b))
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		if p.ID+".txt" != f {
			t.Errorf("%s: id %q does not match the file name", f, p.ID)
		}
		if len(p.Rules) == 0 || len(p.Rules) > MaxListRules {
			t.Errorf("%s: %d rules", f, len(p.Rules))
		}
	}
}
