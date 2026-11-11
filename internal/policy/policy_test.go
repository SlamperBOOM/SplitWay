package policy

import (
	"testing"

	"customvpnclient/internal/rules"
)

func TestPolicyValidate(t *testing.T) {
	ok := New("p1", "Default", "bl", "wl")
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	if ok.Mode != rules.Off || !ok.AllowLocalNetwork {
		t.Fatalf("defaults: %+v", ok)
	}
	for name, p := range map[string]Policy{
		"empty name":     {ID: "p", Name: "", Mode: rules.Off, BlacklistListID: "b", WhitelistListID: "w"},
		"bad mode":       {ID: "p", Name: "n", Mode: "split", BlacklistListID: "b", WhitelistListID: "w"},
		"missing list":   {ID: "p", Name: "n", Mode: rules.Off, BlacklistListID: "b"},
		"same list both": {ID: "p", Name: "n", Mode: rules.Off, BlacklistListID: "x", WhitelistListID: "x"},
	} {
		if err := p.Validate(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestActiveList(t *testing.T) {
	p := New("p", "n", "bl", "wl")
	for mode, want := range map[rules.Mode]string{rules.Off: "", rules.Blacklist: "bl", rules.Whitelist: "wl"} {
		p.Mode = mode
		if got := p.ActiveListID(); got != want {
			t.Errorf("%s: %q, want %q", mode, got, want)
		}
	}
}
