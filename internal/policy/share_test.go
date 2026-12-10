package policy

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"splitway/internal/rules"
)

func TestPolicyShareCodec(t *testing.T) {
	p := Policy{ID: "private-policy-id", ListID: "private-list-id", Name: "Work", Mode: rules.Whitelist}
	l := rules.List{ID: p.ListID, Name: p.Name, Rules: []rules.Rule{
		{Kind: rules.IP, Value: "192.0.2.1"},
		{Kind: rules.App, Value: `C:\Personal\app.exe`, Comment: "app comment"},
		{Kind: rules.DomainWildcard, Value: "*.example.org", Comment: "keep me"},
	}}
	for i := range rules.MaxRules + 1 {
		l.Rules = append(l.Rules, rules.Rule{Kind: rules.Domain, Value: fmt.Sprintf("host%d.example.org", i), Source: "offline-snapshot"})
	}
	out, err := encodeShare(p, l)
	if err != nil || out.OmittedApps != 1 {
		t.Fatalf("omitted %d, %v", out.OmittedApps, err)
	}
	for _, private := range []string{"private-policy-id", "private-list-id", "Personal", "app comment"} {
		if strings.Contains(string(out.Document), private) {
			t.Fatalf("export contains %q", private)
		}
	}
	doc, err := decodeShare(out.Document)
	want := slices.Delete(slices.Clone(l.Rules), 1, 2)
	if err != nil || doc.Name != p.Name || doc.Mode != p.Mode || !slices.Equal(doc.Rules, want) {
		t.Fatalf("decoded policy %q, mode %q, %d rules, %v", doc.Name, doc.Mode, len(doc.Rules), err)
	}

	l.Rules = []rules.Rule{{Kind: rules.App, Value: `C:\Personal\app.exe`}}
	out, err = encodeShare(p, l)
	if err != nil || out.OmittedApps != 1 || !strings.Contains(string(out.Document), `"rules":[]`) {
		t.Fatalf("all-app export %+v, %v", out, err)
	}
}

func TestPolicyShareRejectsInvalidDocument(t *testing.T) {
	const empty = `{"format":"splitway-policy","version":1,"name":"Work","mode":"blacklist","rules":[]}`
	for name, input := range map[string]string{
		"version":  strings.Replace(empty, `"version":1`, `"version":2`, 1),
		"mode":     strings.Replace(empty, "blacklist", "off", 1),
		"name":     strings.Replace(empty, "Work", strings.Repeat("x", 65), 1),
		"null":     strings.Replace(empty, "[]", "null", 1),
		"unknown":  strings.Replace(empty, `"rules"`, `"id":"local","rules"`, 1),
		"trailing": empty + " {}",
		"app":      strings.Replace(empty, "[]", `[{"kind":"app","value":"C:\\private.exe"}]`, 1),
		"invalid":  strings.Replace(empty, "[]", `[{"kind":"ip","value":"private value"}]`, 1),
		"source":   strings.Replace(empty, "[]", `[{"kind":"domain","value":"example.org","source":"../../private"}]`, 1),
		"dupe":     strings.Replace(empty, "[]", `[{"kind":"domain","value":"Example.org"},{"kind":"domain","value":"example.org."}]`, 1),
		"size":     empty + strings.Repeat(" ", 4<<20),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := decodeShare([]byte(input)); err == nil || strings.Contains(err.Error(), "private") {
				t.Fatalf("unexpected validation result %v", err)
			}
		})
	}
}
