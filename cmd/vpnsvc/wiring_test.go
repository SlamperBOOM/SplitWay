package main

import (
	"slices"
	"testing"
)

type fakeRoutes struct{ removed []string }

func (f *fakeRoutes) AddExitRoute(string, bool) error { return nil }
func (f *fakeRoutes) RemoveExitRoute(alias string) error {
	f.removed = append(f.removed, alias)
	return nil
}

func TestRemoveStaleOnlyOwnThings(t *testing.T) {
	e := engines{
		singBox: `C:\Program Files\CustomVPNClient\engines\sing-box\sing-box.exe`,
		openVPN: `C:\Program Files\CustomVPNClient\engines\openvpn\openvpn.exe`,
	}
	routes := &fakeRoutes{}
	var killed, deleted []string
	adapters := 0
	s := staleExits{routes: routes, e: e,
		kill:           func(exe string) (int, error) { killed = append(killed, exe); return 1, nil },
		deleteAdapters: func() ([]string, error) { adapters++; return []string{"CustomVPNClient-OpenVPN"}, nil },
		deleteService: func(name string) (bool, error) {
			deleted = append(deleted, name)
			return true, nil
		},
	}
	removed, err := s.RemoveStale()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(killed, []string{e.singBox, e.openVPN}) {
		t.Errorf("killed %v; only the client's own engine paths may be killed (FR-003)", killed)
	}
	for _, alias := range []string{"CustomVPNClient-OpenVPN", "CustomVPNClient-AmneziaWG", "OpenVPN Data Channel Offload"} {
		if !slices.Contains(routes.removed, alias) {
			t.Errorf("exit route on %s not removed", alias)
		}
	}
	if adapters != 1 || !slices.Contains(removed, "CustomVPNClient-OpenVPN") {
		t.Errorf("left-over OpenVPN adapter: %d deletes, removed %v (003 US13)", adapters, removed)
	}
	if !slices.Equal(deleted, []string{"AmneziaWGTunnel$cvpn-awg"}) || !slices.Contains(removed, "AmneziaWGTunnel$cvpn-awg") {
		t.Errorf("legacy tunnel service: deleted %v, removed %v", deleted, removed)
	}

	// No legacy service: nothing reported for it.
	s.deleteService = func(string) (bool, error) { return false, nil }
	removed, _ = s.RemoveStale()
	if slices.Contains(removed, "AmneziaWGTunnel$cvpn-awg") {
		t.Error("absent legacy service reported as removed")
	}
}
