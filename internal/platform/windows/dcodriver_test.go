package windows

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDeleteDcoDriverDecision(t *testing.T) {
	for _, shared := range []bool{false, true} {
		for _, others := range []bool{false, true} {
			for _, openvpn := range []bool{false, true} {
				got := shouldDeleteDcoDriver(shared, others, openvpn)
				want := !shared && !others && !openvpn
				if got != want {
					t.Errorf("shared=%v others=%v openvpn=%v: delete=%v, want %v", shared, others, openvpn, got, want)
				}
			}
		}
	}
}

func TestDcoAdapterNames(t *testing.T) {
	// Real tapctl 2.7.9 output: GUID, name, hardware ID (002 clean VM run, install.log).
	out := "{0D6F3A2B-1111-4C9E-9D4A-1234567890AB}\tcvpn-ovpn\tovpn-dco\r\n{AAAAAAAA-2222-4C9E-9D4A-1234567890AB}\tOpenVPN Data Channel Offload\tovpn-dco\r\n"
	if got := dcoAdapterNames(out); len(got) != 2 || got[0] != "cvpn-ovpn" || got[1] != "OpenVPN Data Channel Offload" {
		t.Errorf("names %q", got)
	}
	if got := dcoAdapterNames(""); len(got) != 0 {
		t.Errorf("empty list gave %q", got)
	}
}

func TestFindPublishedDriver(t *testing.T) {
	dir := t.TempDir()
	inf := filepath.Join(t.TempDir(), "ovpn-dco.inf")
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(inf, "[Version]\nDriverVer = 11/12/2026,2.8.15.0\n")
	write(filepath.Join(dir, "oem3.inf"), "other driver")
	write(filepath.Join(dir, "machine.inf"), "[Version]\nDriverVer = 11/12/2026,2.8.15.0\n") // not a published oem*.inf
	if got := findPublishedDriver(dir, inf); got != "" {
		t.Fatalf("found %q before publishing", got)
	}
	write(filepath.Join(dir, "oem41.inf"), "[Version]\nDriverVer = 11/12/2026,2.8.15.0\n")
	if got := findPublishedDriver(dir, inf); got != "oem41.inf" {
		t.Fatalf("found %q, want oem41.inf", got)
	}
}

// A package that was in the store before the client's first install belongs to someone else; a
// reinstall over our own record keeps our flag.
func TestDcoDriverShared(t *testing.T) {
	cases := []struct {
		before, recorded string
		recordedShared   bool
		want             bool
	}{
		{"", "", false, false},                 // fresh machine
		{"oem7.inf", "", false, true},          // official OpenVPN published it first
		{"oem7.inf", "oem7.inf", false, false}, // our own upgrade or repair
		{"oem7.inf", "oem7.inf", true, true},   // still someone else's
		{"oem9.inf", "oem7.inf", false, true},  // a different published package existed
	}
	for _, c := range cases {
		if got := dcoDriverShared(c.before, c.recorded, c.recordedShared); got != c.want {
			t.Errorf("%+v: shared=%v", c, got)
		}
	}
}

// An upgrade removes the client's previous package; a shared one stays (002 FR-006).
func TestStaleDcoDriver(t *testing.T) {
	cases := []struct {
		recorded       string
		recordedShared bool
		now, want      string
	}{
		{"", false, "oem12.inf", ""},                 // first install
		{"oem7.inf", false, "oem12.inf", "oem7.inf"}, // our older version
		{"oem7.inf", true, "oem12.inf", ""},          // someone else's package
		{"oem12.inf", false, "oem12.inf", ""},        // repair, same version
		{"OEM12.INF", false, "oem12.inf", ""},        // same name, other case
	}
	for _, c := range cases {
		if got := staleDcoDriver(c.recorded, c.recordedShared, c.now); got != c.want {
			t.Errorf("%+v: got %q", c, got)
		}
	}
}

func TestDcoDriverInstalled(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SystemRoot", root)
	if err := os.MkdirAll(filepath.Join(root, "INF"), 0o750); err != nil {
		t.Fatal(err)
	}
	inf := filepath.Join(t.TempDir(), "ovpn-dco.inf")
	if err := os.WriteFile(inf, []byte("[Version]\nDriverVer = 11/12/2026,2.8.15.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if DcoDriverInstalled(inf) {
		t.Fatal("installed with an empty driver store")
	}
	if err := os.WriteFile(filepath.Join(root, "INF", "oem5.inf"), []byte("[Version]\nDriverVer = 11/12/2026,2.8.15.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !DcoDriverInstalled(inf) {
		t.Fatal("published package not found")
	}
}
