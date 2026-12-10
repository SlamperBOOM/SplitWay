package rules

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func readRulesFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("../../tests/testdata/rules/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestImportValid(t *testing.T) {
	got, res := ImportText(nil, readRulesFile(t, "valid.txt"), false)
	if len(res.Errors) != 0 {
		t.Fatalf("errors: %+v", res.Errors)
	}
	want := []Rule{
		{Kind: Domain, Value: "mybank.example"},
		{Kind: DomainWildcard, Value: "*.mybank.example", Comment: "includes api.mybank.example"},
		{Kind: CIDR, Value: "10.20.0.0/16"},
		{Kind: CIDR, Value: "2001:db8::/32"},
		{Kind: IP, Value: "203.0.113.7"},
		{Kind: IP, Value: "2001:db8::1"},
		{Kind: App, Value: `C:\Program Files\Game\game.exe`},
		{Kind: App, Value: `C:\Tools\vpn-bypass.exe`, Comment: "tool with comment"},
	}
	if res.Added != len(want) || res.Skipped != 2 {
		t.Fatalf("added=%d skipped=%d, want %d and 2", res.Added, res.Skipped, len(want))
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("rules\n got %v\nwant %v", got, want)
	}
}

func TestImportCRLF(t *testing.T) {
	got, res := ImportText(nil, readRulesFile(t, "crlf.txt"), false)
	if len(res.Errors) != 1 || res.Errors[0].Line != 1 || len(got) != 1 || got[0].Value != "windows.example" {
		t.Fatalf("got %v %+v", got, res)
	}
}

func TestImportCommaDomains(t *testing.T) {
	list, result := ImportText(nil, "challenges.cloudflare.com, statsigapi.net, featuregates.org, sentry.io, intercom.io, intercomcdn.com\r\n"+
		"SENTRY.IO., , invalid host, *.example.net\t# shared, comment\r\n"+
		"192.0.2.0/24\r\napp:C:\\Tools\\My, App\\app.exe # local, path\r\n"+
		"single.example # one, two\r\n", false)
	if len(list) != 10 || result.Added != 10 || result.Skipped != 1 || len(result.Errors) != 1 || result.Errors[0].Line != 2 || result.Errors[0].Entry != 3 {
		t.Fatalf("rules %v, result %+v", list, result)
	}
	if list[7].Kind != CIDR || list[6].Comment != "shared, comment" || list[8].Value != `C:\Tools\My, App\app.exe` ||
		list[8].Comment != "local, path" || list[9].Comment != "one, two" {
		t.Fatalf("rules %v", list)
	}
}

func TestImportCommaDomainsListLimit(t *testing.T) {
	var content strings.Builder
	for i := range MaxRules + 1 {
		fmt.Fprintf(&content, "host%d.example,", i)
	}
	got, result := ImportText(nil, content.String(), false)
	if len(got) != MaxRules || len(result.Errors) != 1 || result.Errors[0].Entry != MaxRules+1 || !strings.Contains(result.Errors[0].Message, "5000") {
		t.Fatalf("got %d rules, %d errors", len(got), len(result.Errors))
	}
}

func TestImportCommaDomainsInvalidSharedComment(t *testing.T) {
	_, result := ImportText(nil, "one.example, two.example # "+strings.Repeat("x", 201), false)
	if result.Added != 0 || len(result.Errors) != 1 || result.Errors[0].Line != 1 {
		t.Fatalf("result %+v", result)
	}
}

func TestImportInvalid(t *testing.T) {
	got, res := ImportText(nil, readRulesFile(t, "invalid.txt"), false)
	want := []struct {
		line int
		msg  string
	}{
		{2, "invalid CIDR prefix"},
		{3, "relative path not allowed"},
		{4, `wildcard must start with "*."`},
		{5, "hostname too long"},
		{6, "/0 is rejected"},
		{7, "invalid hostname"},
		{8, "unexpected text after rule"},
		{10, `must end with ".exe"`},
	}
	if len(res.Errors) != len(want) {
		t.Fatalf("errors %+v, want %d", res.Errors, len(want))
	}
	for i, w := range want {
		e := res.Errors[i]
		if e.Line != w.line || !strings.Contains(e.Message, w.msg) {
			t.Errorf("error %d = line %d %q, want line %d %q", i, e.Line, e.Message, w.line, w.msg)
		}
	}
	if res.Added != 1 || len(got) != 1 || got[0].Value != "valid-line.example" {
		t.Fatalf("valid lines must still import: %v %+v", got, res)
	}
}

func TestImportAppendReplace(t *testing.T) {
	existing := []Rule{{Kind: Domain, Value: "keep.example"}, {Kind: IP, Value: "192.0.2.1"}}
	got, res := ImportText(existing, "192.0.2.1\nnew.example\n", false)
	if len(got) != 3 || res.Added != 1 || res.Skipped != 1 {
		t.Fatalf("append: %v %+v", got, res)
	}
	got, res = ImportText(existing, "new.example\n", true)
	if len(got) != 1 || got[0].Value != "new.example" || res.Added != 1 {
		t.Fatalf("replace: %v %+v", got, res)
	}
	if len(existing) != 2 || existing[0].Value != "keep.example" {
		t.Fatal("input slice modified")
	}
}

func TestImportLimit(t *testing.T) {
	var b strings.Builder
	for i := range MaxRules + 3 {
		fmt.Fprintf(&b, "10.%d.%d.%d\n", i/65536, i/256%256, i%256)
	}
	got, res := ImportText(nil, b.String(), false)
	if len(got) != MaxRules || len(res.Errors) != 3 || !strings.Contains(res.Errors[0].Message, "5000") {
		t.Fatalf("len=%d errors=%d %v", len(got), len(res.Errors), res.Errors[:min(1, len(res.Errors))])
	}
}

func TestExportRoundTrip(t *testing.T) {
	list, _ := ImportText(nil, readRulesFile(t, "valid.txt"), false)
	text := ExportText(list)
	// Grouped by kind in precedence order: apps, IPs, domains, wildcards, CIDRs.
	order := []string{"app:", "203.0.113.7", "2001:db8::1", "mybank.example", "*.mybank.example", "10.20.0.0/16", "2001:db8::/32"}
	last := -1
	for _, s := range order {
		i := strings.Index(text, s)
		if i <= last {
			t.Fatalf("export order wrong around %q:\n%s", s, text)
		}
		last = i
	}
	again, res := ImportText(nil, text, false)
	if len(res.Errors) != 0 || res.Skipped != 0 {
		t.Fatalf("re-import: %+v", res)
	}
	if ExportText(again) != text {
		t.Fatalf("round trip changed list:\n%s\n---\n%s", text, ExportText(again))
	}
	if len(again) != len(list) {
		t.Fatalf("round trip lost rules: %d vs %d", len(again), len(list))
	}
}

func TestImport5000Fast(t *testing.T) {
	var b strings.Builder
	for i := range MaxRules {
		switch i % 4 {
		case 0:
			fmt.Fprintf(&b, "host%d.example.com\n", i)
		case 1:
			fmt.Fprintf(&b, "*.w%d.example.org # c\n", i)
		case 2:
			fmt.Fprintf(&b, "10.%d.%d.0/24\n", i/256%256, i%256)
		default:
			fmt.Fprintf(&b, "app:C:\\Apps\\a%d.exe\n", i)
		}
	}
	start := time.Now()
	got, res := ImportText(nil, b.String(), false)
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("5,000 lines took %v (SC-005)", d)
	}
	if len(got) != MaxRules || len(res.Errors) != 0 {
		t.Fatalf("got %d rules, %d errors", len(got), len(res.Errors))
	}
}
