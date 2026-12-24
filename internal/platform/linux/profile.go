// Package linux connects the desktop and the system service to SplitWay's portable core.
package linux

import (
	"encoding/json"
	"errors"
	"strings"

	"splitway/internal/engine"
	"splitway/internal/engine/awg"
	"splitway/internal/engine/openvpn"
	"splitway/internal/profile"
)

var errProfile = errors.New("PROFILE_INVALID: Invalid or unsupported VPN profile")

// Both ends parse the import format. The service never accepts generated
// configuration, commands, path names or a serialized object from a WebView.
func ParseProfile(raw, sourceName string) (profile.Profile, engine.Secrets, error) {
	var p profile.Profile
	if len(raw) > profile.MaxImportSize || strings.IndexByte(raw, 0) >= 0 {
		return p, nil, errProfile
	}
	parsed, err := profile.Parse(raw, sourceName)
	if err != nil {
		return p, nil, errProfile
	}
	if !SupportedTransport(parsed) {
		return p, nil, errProfile
	}
	data, err := json.Marshal(parsed.Settings)
	if err != nil {
		return p, nil, errProfile
	}
	p = profile.Profile{Name: parsed.Name, Protocol: parsed.Protocol, Settings: data}
	if p.Server() == "" {
		return profile.Profile{}, nil, errProfile
	}
	return p, engine.Secrets(parsed.Secrets), nil
}

// SupportedTransport is shared by the manual importer and subscription updates.
func SupportedTransport(parsed profile.Parsed) bool {
	settings, proxy := parsed.Settings.(profile.ProxySettings)
	if !proxy {
		return !parsed.Protocol.IsProxy()
	}
	if settings.Insecure {
		return false
	}
	if parsed.Protocol == profile.VLESS || parsed.Protocol == profile.Trojan {
		return settings.Security == "tls" || settings.Security == "reality"
	}
	return true
}

func ParseVLESS(raw string) (profile.Profile, engine.Secrets, error) {
	p, s, err := ParseProfile(raw, "")
	if err != nil || p.Protocol != profile.VLESS {
		return profile.Profile{}, nil, errProfile
	}
	return p, s, nil
}

// RenderProfile reconstructs a standard, re-parseable profile in memory. In
// particular even a restored backup crosses the same validation boundary.
func RenderProfile(p profile.Profile, values engine.Secrets) (string, error) {
	if profile.Normalize(&p, values) != nil {
		return "", errProfile
	}
	switch p.Protocol {
	case profile.AmneziaWG:
		var s profile.AWGSettings
		if json.Unmarshal(p.Settings, &s) != nil {
			return "", errProfile
		}
		return awg.ProfileText(s, values), nil
	case profile.OpenVPN:
		var s profile.OpenVPNSettings
		if json.Unmarshal(p.Settings, &s) != nil {
			return "", errProfile
		}
		raw, err := openvpn.BuildConfig(s, values)
		if err != nil {
			return "", errProfile
		}
		if s.UserPass {
			raw += "<auth-user-pass>\n" + values[profile.SecretUsername] + "\n" + values[profile.SecretPassword] + "\n</auth-user-pass>\n"
		}
		return raw, nil
	default:
		// A local rename is not an engine setting. Keep it out of the service.
		p.Name = "Splitway"
		raw, err := profile.ExportShareLink(p, values)
		if err != nil {
			return "", errProfile
		}
		return raw, nil
	}
}
