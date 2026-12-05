package profile

import (
	"encoding/json"
	"net"
	"strconv"
	"time"
)

// Protocol identifies the VPN protocol of a profile.
type Protocol string

// Protocols from data-model.md. v1 accepts only AmneziaWG and OpenVPN; the rest are reserved.
const (
	AmneziaWG   Protocol = "amneziawg"
	OpenVPN     Protocol = "openvpn"
	VLESS       Protocol = "vless"
	VMess       Protocol = "vmess"
	Trojan      Protocol = "trojan"
	Shadowsocks Protocol = "shadowsocks"
)

// Profile is a stored VPN connection profile. Settings never contain secrets;
// those live in the DPAPI store behind SecretRef.
type Profile struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	Protocol   Protocol        `json:"protocol"`
	Settings   json.RawMessage `json:"settings"`
	SecretRef  string          `json:"secretRef,omitempty"`
	PolicyID   string          `json:"policyId"`
	KillSwitch bool            `json:"killSwitch"`
	CreatedAt  time.Time       `json:"createdAt"`
	UpdatedAt  time.Time       `json:"updatedAt"`
}

// Server is the address the profile connects to, "host:port" (the first remote for OpenVPN),
// for display; empty when the settings name none. Protocol details stay in this package
// (constitution II), so the GUI shows a server without knowing any protocol.
func (p Profile) Server() string {
	var host string
	var port uint16
	switch p.Protocol {
	case AmneziaWG:
		var s AWGSettings
		if json.Unmarshal(p.Settings, &s) == nil {
			host, port = s.Peer.Endpoint.Host, s.Peer.Endpoint.Port
		}
	case OpenVPN:
		var s OpenVPNSettings
		if json.Unmarshal(p.Settings, &s) == nil && len(s.Remotes) > 0 {
			host, port = s.Remotes[0].Host, s.Remotes[0].Port
		}
	}
	if host == "" {
		return ""
	}
	if port == 0 {
		return host
	}
	return net.JoinHostPort(host, strconv.Itoa(int(port)))
}
