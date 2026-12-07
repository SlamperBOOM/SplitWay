package main

import (
	"slices"
	"testing"
)

// 003 US13: install and service start delete only the client's own ovpn-dco adapters.
func TestOwnAdapters(t *testing.T) {
	for _, c := range []struct {
		listed, want []string
	}{
		{nil, nil},
		{[]string{"OpenVPN Data Channel Offload"}, nil}, // the official client's
		{[]string{"Splitway-OpenVPN"}, []string{"Splitway-OpenVPN"}},
		{[]string{"cvpn-ovpn", "OpenVPN Data Channel Offload", "splitway-openvpn"}, []string{"cvpn-ovpn", "splitway-openvpn"}},
		{[]string{"Splitway-OpenVPN 2"}, nil},
	} {
		if got := ownAdapters(c.listed); !slices.Equal(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.listed, got, c.want)
		}
	}
}
