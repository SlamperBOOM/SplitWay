package profile

import (
	"encoding/base64"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

// AWGSettings are the non-secret settings of an AmneziaWG (or plain WireGuard) profile.
type AWGSettings struct {
	Address    []netip.Prefix `json:"address"`
	DNS        []netip.Addr   `json:"dns,omitempty"`
	MTU        int            `json:"mtu,omitempty"`
	Obfuscated bool           `json:"obfuscated"` // false: plain WireGuard, flagged "no obfuscation"
	// Obfuscation holds validated AmneziaWG options as written: Jc, Jmin, Jmax, S1-S4, H1-H4,
	// I1-I5, and the 3.1 timers and switches. HeaderProtectionKey is a secret, kept apart.
	Obfuscation map[string]string `json:"obfuscation,omitempty"`
	Peer        AWGPeer           `json:"peer"`
}

// AWGPeer is the single server peer.
type AWGPeer struct {
	PublicKey           string         `json:"publicKey"`
	Endpoint            Endpoint       `json:"endpoint"`
	AllowedIPs          []netip.Prefix `json:"allowedIPs,omitempty"`
	PersistentKeepalive string         `json:"persistentKeepalive,omitempty"` // seconds or a range "a-b" (3.1)
}

// Endpoint is a server host (name or IP) and port.
type Endpoint struct {
	Host string `json:"host"`
	Port uint16 `json:"port"`
}

// Secret keys of an AmneziaWG profile.
const (
	SecretPrivateKey   = "privateKey"
	SecretPresharedKey = "presharedKey"
	SecretHeaderKey    = "headerProtectionKey"
)

var awgInterfaceKeys = map[string]string{
	"privatekey": "PrivateKey", "address": "Address", "dns": "DNS", "mtu": "MTU", "listenport": "ListenPort",
	"jc": "Jc", "jmin": "Jmin", "jmax": "Jmax",
	"s1": "S1", "s2": "S2", "s3": "S3", "s4": "S4",
	"h1": "H1", "h2": "H2", "h3": "H3", "h4": "H4",
	"i1": "I1", "i2": "I2", "i3": "I3", "i4": "I4", "i5": "I5",
	// AmneziaWG 3.1 (seen in a real Amnezia export, protocol_version 3.1)
	"headerprotectionkey": "HeaderProtectionKey", "rekeyaftertime": "RekeyAfterTime",
	"rekeytimeout": "RekeyTimeout", "rejectaftertime": "RejectAfterTime",
	"keepalivetimeout": "KeepaliveTimeout", "maxhandshakeattempts": "MaxHandshakeAttempts",
	"randomtrailers": "RandomTrailers", "disablecookies": "DisableCookies",
}

// awgRangeKeys take a number or a range "a-b"; awgSwitchKeys take "on" or "off".
var awgRangeKeys = map[string]bool{"RekeyAfterTime": true, "RekeyTimeout": true, "RejectAfterTime": true,
	"KeepaliveTimeout": true, "MaxHandshakeAttempts": true}

var awgSwitchKeys = map[string]bool{"RandomTrailers": true, "DisableCookies": true}

var awgPeerKeys = map[string]string{
	"publickey": "PublicKey", "presharedkey": "PresharedKey", "endpoint": "Endpoint",
	"allowedips": "AllowedIPs", "persistentkeepalive": "PersistentKeepalive",
}

var wgScriptKeys = map[string]bool{"preup": true, "postup": true, "predown": true, "postdown": true}

// parseAWG parses a WireGuard INI config with optional AmneziaWG obfuscation keys.
func parseAWG(content string) (AWGSettings, map[string]string, error) {
	var s AWGSettings
	secrets := map[string]string{}
	section := ""
	peers := 0
	seen := map[string]bool{}
	obf := map[string]string{}

	for i, raw := range strings.Split(content, "\n") {
		n := i + 1
		line := strings.TrimSpace(raw)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if strings.HasPrefix(line, "[") {
			switch strings.ToLower(line) {
			case "[interface]":
				if seen["[interface]"] {
					return s, nil, lineErr(n, "duplicate [Interface] section")
				}
				section = "interface"
			case "[peer]":
				peers++
				section = "peer"
			default:
				return s, nil, lineErr(n, "unsupported section %s", line)
			}
			seen[strings.ToLower(line)] = true
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return s, nil, lineErr(n, "expected key = value")
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		lk := strings.ToLower(k)
		if wgScriptKeys[lk] {
			return s, nil, lineErr(n, "unsupported key %q (scripts are not allowed)", k)
		}
		var key string
		switch section {
		case "interface":
			key = awgInterfaceKeys[lk]
		case "peer":
			key = awgPeerKeys[lk]
		default:
			return s, nil, lineErr(n, "key outside a section")
		}
		if key == "" {
			return s, nil, lineErr(n, "unsupported key %q", k)
		}
		if peers > 1 {
			continue // reported below
		}
		if err := setAWGKey(&s, secrets, obf, key, v); err != nil {
			return s, nil, lineErr(n, "%s", err.Error())
		}
	}

	if !seen["[interface]"] {
		return s, nil, invalid("amneziawg: [Interface] section is required")
	}
	if peers != 1 {
		return s, nil, invalid("amneziawg: exactly one [Peer] section is required")
	}
	if secrets[SecretPrivateKey] == "" {
		return s, nil, invalid("amneziawg: [Interface] PrivateKey is required")
	}
	if len(s.Address) == 0 {
		return s, nil, invalid("amneziawg: [Interface] Address is required")
	}
	if s.Peer.PublicKey == "" {
		return s, nil, invalid("amneziawg: [Peer] PublicKey is required")
	}
	if s.Peer.Endpoint.Host == "" {
		return s, nil, invalid("amneziawg: [Peer] Endpoint is required")
	}
	if err := checkObfuscation(obf); err != nil {
		return s, nil, err
	}
	if len(obf) > 0 {
		s.Obfuscated, s.Obfuscation = true, obf
	}
	return s, secrets, nil
}

func setAWGKey(s *AWGSettings, secrets, obf map[string]string, key, v string) error {
	switch key {
	case "PrivateKey":
		if !isWGKey(v) {
			return errorf("PrivateKey must be a 32-byte base64 key")
		}
		secrets[SecretPrivateKey] = v
	case "PresharedKey":
		if !isWGKey(v) {
			return errorf("PresharedKey must be a 32-byte base64 key")
		}
		secrets[SecretPresharedKey] = v
	case "PublicKey":
		if !isWGKey(v) {
			return errorf("PublicKey must be a 32-byte base64 key")
		}
		s.Peer.PublicKey = v
	case "Address":
		for _, a := range splitList(v) {
			p, err := parsePrefixOrAddr(a)
			if err != nil {
				return errorf("Address %q is not an IP address or prefix", a)
			}
			s.Address = append(s.Address, p)
		}
	case "AllowedIPs":
		for _, a := range splitList(v) {
			p, err := parsePrefixOrAddr(a)
			if err != nil {
				return errorf("AllowedIPs %q is not an IP prefix", a)
			}
			s.Peer.AllowedIPs = append(s.Peer.AllowedIPs, p)
		}
	case "DNS":
		for _, a := range splitList(v) {
			ip, err := netip.ParseAddr(a)
			if err != nil {
				return errorf("DNS %q is not an IP address (search domains are not supported)", a)
			}
			s.DNS = append(s.DNS, ip)
		}
	case "MTU":
		m, err := strconv.Atoi(v)
		if err != nil || m < 576 || m > 9000 {
			return errorf("MTU must be between 576 and 9000")
		}
		s.MTU = m
	case "ListenPort":
		if _, err := parsePort(v); err != nil {
			return err
		}
	case "Endpoint":
		e, err := parseEndpoint(v)
		if err != nil {
			return err
		}
		s.Peer.Endpoint = e
	case "PersistentKeepalive":
		if !validRange(v, 65535) {
			return errorf("PersistentKeepalive must be 0-65535 or a range a-b")
		}
		s.Peer.PersistentKeepalive = v
	case "HeaderProtectionKey":
		if !isWGKey(v) {
			return errorf("HeaderProtectionKey must be a 32-byte base64 key")
		}
		secrets[SecretHeaderKey] = v
	default: // AmneziaWG options
		if awgRangeKeys[key] && !validRange(v, 1<<32-1) {
			return errorf("%s must be a number or a range a-b with a <= b", key)
		}
		if awgSwitchKeys[key] && v != "on" && v != "off" {
			return errorf("%s must be \"on\" or \"off\"", key)
		}
		if v == "" {
			return errorf("%s must not be empty", key)
		}
		obf[key] = v
	}
	return nil
}

// checkObfuscation range-checks the AmneziaWG values (contracts/profile-import.md).
func checkObfuscation(obf map[string]string) error {
	_, hasJc := obf["Jc"]
	_, hasJmin := obf["Jmin"]
	_, hasJmax := obf["Jmax"]
	if (hasJc || hasJmin || hasJmax) && (!hasJc || !hasJmin || !hasJmax) {
		return invalid("amneziawg: Jc, Jmin and Jmax must be set together")
	}
	if hasJc {
		jc, err1 := strconv.Atoi(obf["Jc"])
		jmin, err2 := strconv.Atoi(obf["Jmin"])
		jmax, err3 := strconv.Atoi(obf["Jmax"])
		switch {
		case err1 != nil || err2 != nil || err3 != nil:
			return invalid("amneziawg: Jc, Jmin and Jmax must be integers")
		case jc < 1 || jc > 128:
			return invalid("amneziawg: Jc must be between 1 and 128")
		case jmin < 0:
			return invalid("amneziawg: Jmin must be 0 or greater")
		case jmax >= 1280:
			return invalid("amneziawg: Jmax must be smaller than 1280")
		case jmin >= jmax:
			return invalid("amneziawg: Jmin must be smaller than Jmax")
		}
	}
	for _, k := range []string{"S1", "S2", "S3", "S4"} {
		if v, ok := obf[k]; ok {
			if n, err := strconv.Atoi(v); err != nil || n < 0 {
				return invalid("amneziawg: %s must be a non-negative integer", k)
			}
		}
	}
	for _, k := range []string{"H1", "H2", "H3", "H4"} {
		if v, ok := obf[k]; ok && !validRange(v, 1<<32-1) {
			return invalid("amneziawg: %s must be a 32-bit number or a range a-b", k)
		}
	}
	return nil
}

// validRange accepts "n" or "a-b" with a <= b, both at most max.
func validRange(v string, max uint64) bool {
	lo, hi, isRange := strings.Cut(v, "-")
	a, err := strconv.ParseUint(strings.TrimSpace(lo), 10, 64)
	if err != nil || a > max {
		return false
	}
	if !isRange {
		return true
	}
	b, err := strconv.ParseUint(strings.TrimSpace(hi), 10, 64)
	return err == nil && a <= b && b <= max
}

func isWGKey(v string) bool {
	b, err := base64.StdEncoding.DecodeString(v)
	return err == nil && len(b) == 32
}

func splitList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parsePrefixOrAddr(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		return netip.ParsePrefix(s)
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}

func parsePort(v string) (uint16, error) {
	p, err := strconv.Atoi(v)
	if err != nil || p < 1 || p > 65535 {
		return 0, errorf("port must be between 1 and 65535")
	}
	return uint16(p), nil
}

func parseEndpoint(v string) (Endpoint, error) {
	host, port, err := net.SplitHostPort(v)
	if err != nil || host == "" {
		return Endpoint{}, errorf("Endpoint must be host:port")
	}
	p, err := parsePort(port)
	if err != nil {
		return Endpoint{}, err
	}
	return Endpoint{Host: host, Port: p}, nil
}
