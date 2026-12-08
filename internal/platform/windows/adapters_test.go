package windows

import (
	"net"
	"testing"
)

func TestAdapterStats(t *testing.T) {
	ifs, err := net.Interfaces()
	if err != nil || len(ifs) == 0 {
		t.Skip("no interfaces")
	}
	for _, i := range ifs {
		if _, _, err := AdapterStats(i.Name); err != nil {
			t.Errorf("AdapterStats(%q): %v", i.Name, err)
		}
	}
	if _, _, err := AdapterStats("no-such-adapter-cvpn"); err == nil {
		t.Error("unknown adapter accepted")
	}
}

func TestDefaultDNS(t *testing.T) {
	// Machine-dependent: only checks the call works and returns plausible addresses.
	for _, a := range DefaultDNS() {
		if !a.IsValid() || a.IsUnspecified() {
			t.Errorf("implausible DNS server %v", a)
		}
	}
	t.Logf("default DNS: %v", DefaultDNS())
}

func TestAdapterPrefixes(t *testing.T) {
	if ps, err := AdapterPrefixes("no-such-adapter-cvpn"); err == nil || len(ps) != 0 {
		t.Fatalf("unknown adapter: %v, %v", ps, err)
	}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		ps, err := AdapterPrefixes(i.Name)
		if err != nil {
			t.Errorf("AdapterPrefixes(%q): %v", i.Name, err)
		}
		for _, p := range ps {
			if p != p.Masked() {
				t.Errorf("%s: prefix %s not masked", i.Name, p)
			}
		}
	}
}
