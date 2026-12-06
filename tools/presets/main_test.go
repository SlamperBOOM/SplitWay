package main

import (
	"encoding/json"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

const delegated = `2|ripencc|20261205|5|19830705|20261204|+0100
ripencc|*|ipv4|*|4|summary
ripencc|RU|ipv4|198.51.100.0|128|20100101|allocated|a
ripencc|RU|ipv4|198.51.100.128|128|20100101|allocated|b
ripencc|RU|ipv4|203.0.113.0|256|20100101|assigned|c
ripencc|RU|ipv4|203.0.113.64|64|20100101|assigned|d
ripencc|DE|ipv4|192.0.2.0|256|20100101|allocated|e
ripencc|RU|ipv6|2001:db8::|32|20100101|allocated|f
ripencc|RU|ipv4|192.0.2.0|96|20100101|allocated|g
ripencc|RU|asn|64496|1|20100101|allocated|h
ripencc||ipv4|192.0.2.128|128||available|
`

func TestCountryPrefixes(t *testing.T) {
	got, err := countryPrefixes(strings.NewReader(delegated), "RU")
	if err != nil {
		t.Fatal(err)
	}
	// Adjacent halves join, a contained range disappears, a count that is not a power of two
	// (96) becomes two prefixes; other countries, IPv6, ASNs and unassigned space are left out.
	want := []netip.Prefix{
		netip.MustParsePrefix("192.0.2.0/26"),
		netip.MustParsePrefix("192.0.2.64/27"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	again, _ := countryPrefixes(strings.NewReader(delegated), "RU")
	if !slices.Equal(again, got) {
		t.Fatal("output is not stable")
	}
	if _, err := countryPrefixes(strings.NewReader("ripencc|RU|ipv4|not-an-ip|256|x|allocated\n"), "RU"); err == nil {
		t.Fatal("bad line accepted")
	}
}

func TestIndex(t *testing.T) {
	b, err := index(map[string][]byte{"b.txt": []byte("# id: b\n# version: 2026-12-02\n"), "a.txt": []byte("# id: a\n# version: 2026-12-01\n")})
	if err != nil {
		t.Fatal(err)
	}
	var got []indexEntry
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "a" || got[0].Version != "2026-12-01" || got[1].ID != "b" || len(got[0].SHA256) != 64 {
		t.Fatalf("%+v", got)
	}
}

func TestStampVersion(t *testing.T) {
	src := "# id: x\n# name: X\n# version: 2000-01-01\nexample.com\n"
	got := stampVersion(src, "2026-12-06")
	if !strings.Contains(got, "# version: 2026-12-06\n") || strings.Contains(got, "2000-01-01") || !strings.HasSuffix(got, "example.com\n") {
		t.Fatalf("%q", got)
	}
	if got := stampVersion("# id: x\nexample.com\n", "2026-12-06"); !strings.HasPrefix(got, "# id: x\n# version: 2026-12-06\n") {
		t.Fatalf("no version line: %q", got)
	}
}
