package awg

import "testing"

// 003 US7: the tunnel MTU follows the link to the server when the profile sets none.
func TestTunnelMTU(t *testing.T) {
	for _, c := range []struct {
		link int
		v6   bool
		want int
	}{
		{1500, false, 1420},
		{1500, true, 1420},
		{1492, true, 1412},
		{1492, false, 1420},
		{1400, false, 1340},
		{1300, true, 1280},
		{0, false, 1420},
		{0, true, 1420},
	} {
		if got := TunnelMTU(c.link, c.v6); got != c.want {
			t.Errorf("TunnelMTU(%d, %v) = %d, want %d", c.link, c.v6, got, c.want)
		}
	}
}
