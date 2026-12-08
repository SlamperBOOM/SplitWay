package main

import (
	"slices"
	"testing"
)

// Setup keeps the current device. Uninstall removes it while preserving other programs' adapters.
func TestOwnAdapters(t *testing.T) {
	for _, c := range []struct {
		listed, want   []string
		includeCurrent bool
	}{
		{nil, nil, true},
		{[]string{"OpenVPN Data Channel Offload"}, nil, true},
		{[]string{"Splitway-OpenVPN"}, []string{"Splitway-OpenVPN"}, true},
		{[]string{"cvpn-ovpn", "OpenVPN Data Channel Offload", "splitway-openvpn"}, []string{"cvpn-ovpn", "splitway-openvpn"}, true},
		{[]string{"cvpn-ovpn", "Splitway-OpenVPN"}, []string{"cvpn-ovpn"}, false},
		{[]string{"Splitway-OpenVPN 2"}, nil, true},
	} {
		if got := ownAdapters(c.listed, c.includeCurrent); !slices.Equal(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.listed, got, c.want)
		}
	}
}
