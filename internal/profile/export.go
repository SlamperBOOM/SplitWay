package profile

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
)

func Extension(p Protocol) string {
	switch p {
	case OpenVPN:
		return ".ovpn"
	case AmneziaWG:
		return ".conf"
	}
	return ""
}
func joinAddresses[T fmt.Stringer](a []T) string {
	values := make([]string, len(a))
	for i, v := range a {
		values[i] = v.String()
	}
	return strings.Join(values, ", ")
}

// Portable renders only validated stored fields. Reject any lossy conversion.
func Portable(p Profile, secrets map[string]string) (string, error) {
	if err := Normalize(&p, secrets); err != nil {
		return "", err
	}
	var b strings.Builder
	var original any
	switch p.Protocol {
	case OpenVPN:
		var s OpenVPNSettings
		if err := json.Unmarshal(p.Settings, &s); err != nil {
			return "", err
		}
		original = s
		b.WriteString(s.Config + "\n")
		for _, k := range []string{SecretKey, SecretTLSAuth, SecretTLSCrypt, SecretTLSCryptV2} {
			if v := secrets[k]; v != "" {
				fmt.Fprintf(&b, "<%s>\n%s\n</%s>\n", k, v, k)
			}
		}
		if s.UserPass {
			fmt.Fprintf(&b, "<auth-user-pass>\n%s\n%s\n</auth-user-pass>\n", secrets[SecretUsername], secrets[SecretPassword])
		}
	case AmneziaWG:
		var s AWGSettings
		if err := json.Unmarshal(p.Settings, &s); err != nil {
			return "", err
		}
		original = s
		line := func(k, v string) {
			if v != "" {
				fmt.Fprintf(&b, "%s = %s\n", k, v)
			}
		}
		b.WriteString("[Interface]\n")
		line("PrivateKey", secrets[SecretPrivateKey])
		line("Address", joinAddresses(s.Address))
		line("DNS", joinAddresses(s.DNS))
		if s.MTU != 0 {
			line("MTU", fmt.Sprint(s.MTU))
		}
		for _, k := range slices.Sorted(maps.Keys(s.Obfuscation)) {
			line(k, s.Obfuscation[k])
		}
		line("HeaderProtectionKey", secrets[SecretHeaderKey])
		b.WriteString("\n[Peer]\n")
		line("PublicKey", s.Peer.PublicKey)
		line("PresharedKey", secrets[SecretPresharedKey])
		line("Endpoint", p.Server())
		line("AllowedIPs", joinAddresses(s.Peer.AllowedIPs))
		line("PersistentKeepalive", s.Peer.PersistentKeepalive)
	default:
		return "", invalid("unsupported profile type")
	}
	out := b.String()
	check, err := Parse(out, "profile"+Extension(p.Protocol))
	if err != nil || !reflect.DeepEqual(original, check.Settings) || !maps.Equal(secrets, check.Secrets) {
		return "", invalid("incomplete portable profile")
	}
	return out, nil
}
