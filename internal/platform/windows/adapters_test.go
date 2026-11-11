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
