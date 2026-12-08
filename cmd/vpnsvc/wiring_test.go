package main

import (
	"errors"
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
		singBox: `C:\Program Files\Splitway\engines\sing-box\sing-box.exe`,
		openVPN: `C:\Program Files\Splitway\engines\openvpn\openvpn.exe`,
	}
	routes := &fakeRoutes{}
	var killed, deleted []string
	resets := 0
	s := staleExits{routes: routes, e: e,
		kill: func(exe string) (int, error) { killed = append(killed, exe); return 1, nil },
		resetOpenVPN: func() (bool, error) {
			if !slices.Contains(killed, e.openVPN) {
				t.Error("reset the adapter before stopping OpenVPN")
			}
			resets++
			return true, nil
		},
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
	for _, alias := range []string{"Splitway-OpenVPN", "Splitway-AmneziaWG", "OpenVPN Data Channel Offload"} {
		if !slices.Contains(routes.removed, alias) {
			t.Errorf("exit route on %s not removed", alias)
		}
	}
	if resets != 1 || !slices.Contains(removed, "Splitway-OpenVPN configuration") {
		t.Errorf("OpenVPN adapter configuration: %d resets, removed %v", resets, removed)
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

	stopError := errors.New("openvpn.exe still running")
	s.kill = func(exe string) (int, error) {
		if exe == e.openVPN {
			return 0, stopError
		}
		return 1, nil
	}
	s.resetOpenVPN = func() (bool, error) { t.Error("reset a running OpenVPN adapter"); return false, nil }
	if _, err := s.RemoveStale(); !errors.Is(err, stopError) {
		t.Fatalf("RemoveStale error = %v, want %v", err, stopError)
	}
}
