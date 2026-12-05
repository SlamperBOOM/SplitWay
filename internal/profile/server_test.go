package profile

import (
	"encoding/json"
	"testing"
)

func TestServer(t *testing.T) {
	raw := func(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
	cases := []struct {
		p    Profile
		want string
	}{
		{Profile{Protocol: AmneziaWG, Settings: raw(AWGSettings{Peer: AWGPeer{Endpoint: Endpoint{Host: "vpn.example.com", Port: 51820}}})}, "vpn.example.com:51820"},
		{Profile{Protocol: AmneziaWG, Settings: raw(AWGSettings{Peer: AWGPeer{Endpoint: Endpoint{Host: "2001:db8::1", Port: 443}}})}, "[2001:db8::1]:443"},
		{Profile{Protocol: OpenVPN, Settings: raw(OpenVPNSettings{Remotes: []Remote{{Host: "203.0.113.5", Port: 1194}, {Host: "198.51.100.9", Port: 443}}})}, "203.0.113.5:1194"},
		{Profile{Protocol: OpenVPN, Settings: raw(OpenVPNSettings{})}, ""},
		{Profile{Protocol: VLESS, Settings: raw(map[string]string{})}, ""},
		{Profile{Protocol: AmneziaWG, Settings: json.RawMessage("not json")}, ""},
	}
	for _, c := range cases {
		if got := c.p.Server(); got != c.want {
			t.Errorf("%s: got %q, want %q", c.p.Protocol, got, c.want)
		}
	}
}
