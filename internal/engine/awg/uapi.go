package awg

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"splitway/internal/profile"
)

// keyOrder is the canonical order of AmneziaWG options in the written config.
var keyOrder = []string{"Jc", "Jmin", "Jmax", "S1", "S2", "S3", "S4", "H1", "H2", "H3", "H4",
	"I1", "I2", "I3", "I4", "I5", "RekeyAfterTime", "RekeyTimeout", "RejectAfterTime",
	"KeepaliveTimeout", "MaxHandshakeAttempts", "RandomTrailers", "DisableCookies"}

// uapiKeys maps the profile's AmneziaWG option names to amneziawg-go UAPI keys (research R1).
var uapiKeys = map[string]string{"Jc": "jc", "Jmin": "jmin", "Jmax": "jmax",
	"S1": "s1", "S2": "s2", "S3": "s3", "S4": "s4", "H1": "h1", "H2": "h2", "H3": "h3", "H4": "h4",
	"I1": "i1", "I2": "i2", "I3": "i3", "I4": "i4", "I5": "i5",
	"RekeyAfterTime": "rekey_after_time", "RekeyTimeout": "rekey_timeout",
	"RejectAfterTime": "reject_after_time", "KeepaliveTimeout": "keepalive_timeout",
	"MaxHandshakeAttempts": "max_handshake_attempts",
	"RandomTrailers":       "random_trailers", "DisableCookies": "disable_cookies"}

// BuildUAPI translates a stored profile into the amneziawg-go UAPI set text (data-model.md):
// keys base64 to hex, ranges as written, on/off to true/false, AllowedIPs covering everything
// the data plane sends to the exit and no routes (the platform layer owns routes and DNS,
// contract rule 4). Addresses and MTU are not UAPI; the device code applies them. The settings
// are first re-validated with the importer, so a tampered store cannot inject options.
func BuildUAPI(s profile.AWGSettings, secrets map[string]string, endpoint netip.AddrPort) (string, error) {
	if _, err := profile.Parse(ProfileText(s, secrets), "stored.conf"); err != nil {
		return "", fmt.Errorf("amneziawg: stored profile failed validation: %w", err)
	}
	var b strings.Builder
	line := func(k, v string) { fmt.Fprintf(&b, "%s=%s\n", k, v) }
	key := func(k, b64 string) error {
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil || len(raw) != 32 {
			return fmt.Errorf("amneziawg: %s is not a 32-byte key", k)
		}
		line(k, hex.EncodeToString(raw))
		return nil
	}
	if err := key("private_key", secrets[profile.SecretPrivateKey]); err != nil {
		return "", err
	}
	for _, k := range sortedKeys(s.Obfuscation) {
		v := s.Obfuscation[k]
		switch v {
		case "on":
			v = "true"
		case "off":
			v = "false"
		}
		line(uapiKeys[k], v)
	}
	if hpk := secrets[profile.SecretHeaderKey]; hpk != "" {
		if err := key("header_protection_key", hpk); err != nil {
			return "", err
		}
	}
	line("replace_peers", "true")
	if err := key("public_key", s.Peer.PublicKey); err != nil {
		return "", err
	}
	if psk := secrets[profile.SecretPresharedKey]; psk != "" {
		if err := key("preshared_key", psk); err != nil {
			return "", err
		}
	}
	line("endpoint", endpoint.String())
	if s.Peer.PersistentKeepalive != "" {
		line("persistent_keepalive_interval", s.Peer.PersistentKeepalive)
	}
	line("replace_allowed_ips", "true")
	line("allowed_ip", "0.0.0.0/0")
	if hasIPv6(s) {
		line("allowed_ip", "::/0")
	}
	return b.String(), nil
}

func hasIPv6(s profile.AWGSettings) bool {
	for _, a := range s.Address {
		if a.Addr().Is6() {
			return true
		}
	}
	return false
}

func sortedKeys(obf map[string]string) []string {
	keys := make([]string, 0, len(obf))
	for k := range obf {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int {
		ia, ib := slices.Index(keyOrder, a), slices.Index(keyOrder, b)
		if ia < 0 || ib < 0 { // unknown keys last; the re-validation rejects them
			return strings.Compare(fmt.Sprint(ia < 0, a), fmt.Sprint(ib < 0, b))
		}
		return ia - ib
	})
	return keys
}

// ProfileText renders the importer’s INI format for a trusted in-memory handoff.
// As for BuildUAPI, the application owns routing, so the peer covers the whole tunnel.
func ProfileText(s profile.AWGSettings, secrets map[string]string) string {
	var b strings.Builder
	line := func(k, v string) { fmt.Fprintf(&b, "%s = %s\r\n", k, v) }

	b.WriteString("[Interface]\r\n")
	line("PrivateKey", secrets[profile.SecretPrivateKey])
	addrs := make([]string, len(s.Address))
	for i, a := range s.Address {
		addrs[i] = a.String()
	}
	line("Address", strings.Join(addrs, ", "))
	if len(s.DNS) > 0 {
		dns := make([]string, 0, len(s.DNS))
		for _, ip := range s.DNS {
			dns = append(dns, ip.String())
		}
		line("DNS", strings.Join(dns, ", "))
	}
	if s.MTU > 0 {
		line("MTU", strconv.Itoa(s.MTU))
	}
	for _, k := range sortedKeys(s.Obfuscation) {
		line(k, s.Obfuscation[k])
	}
	if hpk := secrets[profile.SecretHeaderKey]; hpk != "" {
		line("HeaderProtectionKey", hpk)
	}

	b.WriteString("\r\n[Peer]\r\n")
	line("PublicKey", s.Peer.PublicKey)
	if psk := secrets[profile.SecretPresharedKey]; psk != "" {
		line("PresharedKey", psk)
	}
	if hasIPv6(s) {
		line("AllowedIPs", "0.0.0.0/0, ::/0")
	} else {
		line("AllowedIPs", "0.0.0.0/0")
	}
	line("Endpoint", net.JoinHostPort(s.Peer.Endpoint.Host, strconv.Itoa(int(s.Peer.Endpoint.Port))))
	if s.Peer.PersistentKeepalive != "" {
		line("PersistentKeepalive", s.Peer.PersistentKeepalive)
	}
	return b.String()
}
