package profile

import (
	"encoding/json"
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
