package windows

import "testing"

func TestBestDefault(t *testing.T) {
	ours := []string{"CustomVPN TUN", "cvpn-awg"}
	for _, tc := range []struct {
		name string
		rs   []defaultRoute
		want string
	}{
		{"none", nil, ""},
		{"lowest metric wins", []defaultRoute{{"Wi-Fi", 55}, {"Ethernet", 25}}, "Ethernet"},
		{"own adapters ignored", []defaultRoute{{"cvpn-awg", 5}, {"CustomVPN TUN", 1}, {"Wi-Fi", 55}}, "Wi-Fi"},
		{"only own adapters", []defaultRoute{{"cvpn-awg", 9000}}, ""},
	} {
		if got := bestDefault(tc.rs, ours); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// The real watcher starts, reads the current default route, and stops (no admin rights needed).
func TestWatchNetworkStartsAndStops(t *testing.T) {
	w, err := WatchNetwork("CustomVPN TUN")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	for range w.Events() {
	}
}
