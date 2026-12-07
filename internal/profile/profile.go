package profile

import (
	"encoding/json"
	"net"
	"strconv"
	"time"
)

// Protocol identifies the VPN protocol of a profile.
type Protocol string

// Protocols from data-model.md. The proxy protocols come from share links (003 US10, T145).
const (
	AmneziaWG   Protocol = "amneziawg"
	OpenVPN     Protocol = "openvpn"
	VLESS       Protocol = "vless"
	VMess       Protocol = "vmess"
	Trojan      Protocol = "trojan"
	Shadowsocks Protocol = "shadowsocks"
	Hysteria2   Protocol = "hysteria2"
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
	// FailoverProfileID names the backup profile connected after 3 failed reconnect attempts
	// (003 US8); empty: none.
	FailoverProfileID string `json:"failoverProfileId,omitempty"`
	// SubscriptionID names the subscription that created the profile (003 US11); empty: none.
	SubscriptionID string    `json:"subscriptionId,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// Server is the address the profile connects to, "host:port" (the first remote for OpenVPN),
// for display; empty when the settings name none. Protocol details stay in this package
// (constitution II), so the GUI shows a server without knowing any protocol.
func (p Profile) Server() string {
	host, port := p.endpoint()
	if host == "" {
		return ""
	}
	if port == 0 {
		return host
	}
	return net.JoinHostPort(host, strconv.Itoa(int(port)))
}

// Host is the server name or IP the profile connects to (the first remote for OpenVPN); empty
// when the settings name none.
func (p Profile) Host() string {
	h, _ := p.endpoint()
	return h
}

func (p Profile) endpoint() (host string, port uint16) {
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
	case VLESS, VMess, Trojan, Shadowsocks, Hysteria2:
		var s ProxySettings
		if json.Unmarshal(p.Settings, &s) == nil {
			host, port = s.Server, s.Port
		}
	}
	return host, port
}

// IsProxy reports whether p runs as a sing-box outbound (VLESS, VMess, Trojan, Shadowsocks,
// Hysteria2).
func (p Protocol) IsProxy() bool {
	return p == VLESS || p == VMess || p == Trojan || p == Shadowsocks || p == Hysteria2
}

// ProxySettings are the stored settings of a proxy profile (contracts/sharelinks.md). The user id
// or password lives in the secret store (SecretUUID, SecretPassword; Hysteria2 obfuscation:
// SecretObfsPassword).
type ProxySettings struct {
	Server           string   `json:"server"`
	Port             uint16   `json:"port"`
	Transport        string   `json:"transport,omitempty"` // "" (tcp), ws, grpc, http
	Path             string   `json:"path,omitempty"`
	Host             string   `json:"host,omitempty"` // ws Host header; http hosts, comma separated
	EarlyData        int      `json:"earlyData,omitempty"`
	ServiceName      string   `json:"serviceName,omitempty"`
	Security         string   `json:"security,omitempty"` // "" (none), tls, reality
	SNI              string   `json:"sni,omitempty"`
	ALPN             []string `json:"alpn,omitempty"`
	Fingerprint      string   `json:"fingerprint,omitempty"`
	Insecure         bool     `json:"insecure,omitempty"`
	RealityPublicKey string   `json:"realityPublicKey,omitempty"`
	RealityShortID   string   `json:"realityShortId,omitempty"`
	Flow             string   `json:"flow,omitempty"`    // VLESS
	Cipher           string   `json:"cipher,omitempty"`  // VMess
	AlterID          int      `json:"alterId,omitempty"` // VMess
	Method           string   `json:"method,omitempty"`  // Shadowsocks
	Obfs             string   `json:"obfs,omitempty"`    // Hysteria2: "" or salamander
}
