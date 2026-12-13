package profile

import (
	"slices"
	"strings"
)

// OpenVPNSettings are the non-secret settings of an OpenVPN profile.
type OpenVPNSettings struct {
	// Config is the sanitized config: allow-listed directives and the non-secret inline
	// blocks (<ca>, <cert>). Secret blocks are added by the adapter at launch.
	Config   string   `json:"config"`
	Remotes  []Remote `json:"remotes"`
	Cert     bool     `json:"cert"`     // client certificate authentication
	UserPass bool     `json:"userPass"` // username/password authentication
}

// Remote is one OpenVPN server address.
type Remote struct {
	Host  string `json:"host"`
	Port  uint16 `json:"port"`
	Proto string `json:"proto"`
}

// Secret keys of an OpenVPN profile (map keys, not credentials).
//
//nolint:gosec // G101 false positive: these are names of secret fields
const (
	SecretKey        = "key"
	SecretTLSAuth    = "tls-auth"
	SecretTLSCrypt   = "tls-crypt"
	SecretTLSCryptV2 = "tls-crypt-v2"
	SecretUsername   = "username"
	SecretPassword   = "password"
)

// ovpnAllowed is the directive allow-list (contracts/profile-import.md). Changing it needs a
// contract change and a test.
var ovpnAllowed = map[string]bool{
	"client": true, "dev": true, "proto": true, "remote": true, "remote-random": true,
	"resolv-retry": true, "nobind": true, "persist-key": true, "persist-tun": true,
	"remote-cert-tls": true, "verify-x509-name": true, "cipher": true, "data-ciphers": true,
	"data-ciphers-fallback": true, "auth": true, "tls-version-min": true, "tls-cipher": true,
	"tls-ciphersuites": true, "key-direction": true, "compress": true, "reneg-sec": true,
	"ping": true, "ping-restart": true, "keepalive": true, "connect-retry": true,
	"connect-timeout": true, "tun-mtu": true, "mssfix": true, "fragment": true, "sndbuf": true,
	"rcvbuf": true, "auth-nocache": true, "auth-user-pass": true, "http-proxy": true,
	"socks-proxy": true, "verb": true, "mute": true,
	// Added 2026-11-08 after a real Access Server profile (contract updated).
	"explicit-exit-notify": true, "tls-client": true, "ncp-ciphers": true,
}

// ovpnIgnored are accepted but never passed on; the client controls routing and DNS.
var ovpnIgnored = map[string]bool{
	"redirect-gateway": true, "route": true, "route-ipv6": true, "route-gateway": true,
	"dhcp-option": true, "block-outside-dns": true, "pull": true, "pull-filter": true,
	"topology": true, "ifconfig": true,
	"setenv": true, "ignore-unknown-option": true, // only matter for scripts or unknown options
}

var ovpnScripts = map[string]bool{
	"up": true, "down": true, "route-up": true, "route-pre-down": true, "ipchange": true,
	"tls-verify": true, "auth-user-pass-verify": true, "client-connect": true,
	"client-disconnect": true, "learn-address": true, "plugin": true, "script-security": true,
	"iproute": true,
}

// ovpnBlocks are the inline blocks allowed; true marks secret content.
var ovpnBlocks = map[string]bool{
	"ca": false, "cert": false, "key": true, "tls-auth": true, "tls-crypt": true,
	"tls-crypt-v2": true, "auth-user-pass": true,
}

var ovpnProtos = []string{"udp", "tcp", "udp4", "udp6", "tcp4", "tcp6", "tcp-client"}

func parseOpenVPN(content string) (OpenVPNSettings, map[string]string, error) {
	var s OpenVPNSettings
	secrets := map[string]string{}
	blocks := map[string]string{}
	var out []string
	proto := "udp"
	authDirective := false
	ncp, hasDataCiphers := "", false

	lines := strings.Split(content, "\n")
	for i := 0; i < len(lines); i++ {
		n := i + 1
		line := strings.TrimSpace(lines[i])
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if strings.HasPrefix(line, "<") && strings.HasSuffix(line, ">") && !strings.HasPrefix(line, "</") {
			name := line[1 : len(line)-1]
			if _, ok := ovpnBlocks[name]; !ok {
				return s, nil, lineErr(n, "unsupported inline block <%s>", name)
			}
			end := "</" + name + ">"
			var body []string
			j := i + 1
			for ; j < len(lines) && strings.TrimSpace(lines[j]) != end; j++ {
				body = append(body, strings.TrimRight(lines[j], "\r"))
			}
			if j == len(lines) {
				return s, nil, lineErr(n, "inline block <%s> is not closed", name)
			}
			if _, dup := blocks[name]; dup {
				return s, nil, lineErr(n, "duplicate inline block <%s>", name)
			}
			text := strings.TrimSpace(strings.Join(body, "\n"))
			if text == "" {
				return s, nil, lineErr(n, "inline block <%s> is empty", name)
			}
			blocks[name] = text
			i = j
			continue
		}

		f := strings.Fields(line)
		d, args := f[0], f[1:]
		switch {
		case ovpnScripts[d]:
			return s, nil, lineErr(n, "unsupported directive %q (scripts are not allowed)", d)
		case ovpnIgnored[d]:
			continue
		case d != "auth-user-pass" && isBlockName(d):
			return s, nil, lineErr(n, "file references are not allowed; embed the content inline")
		case !ovpnAllowed[d]:
			return s, nil, lineErr(n, "unsupported directive %q", d)
		}
		switch d {
		case "dev":
			if len(args) != 1 || args[0] != "tun" {
				return s, nil, lineErr(n, `only "dev tun" is supported`)
			}
		case "proto":
			if len(args) != 1 || !slices.Contains(ovpnProtos, args[0]) {
				return s, nil, lineErr(n, "unsupported proto")
			}
			proto = args[0]
		case "remote":
			if len(args) < 1 || len(args) > 3 {
				return s, nil, lineErr(n, "remote needs host [port] [proto]")
			}
			r := Remote{Host: args[0], Port: 1194}
			if len(args) >= 2 {
				p, err := parsePort(args[1])
				if err != nil {
					return s, nil, lineErr(n, "%s", err.Error())
				}
				r.Port = p
			}
			if len(args) == 3 {
				if !slices.Contains(ovpnProtos, args[2]) {
					return s, nil, lineErr(n, "unsupported proto")
				}
				r.Proto = args[2]
			}
			s.Remotes = append(s.Remotes, r)
		case "compress":
			if len(args) > 1 || (len(args) == 1 && args[0] != "lz4" && args[0] != "lz4-v2") {
				return s, nil, lineErr(n, "compress accepts no argument, lz4, or lz4-v2")
			}
		case "auth-user-pass":
			if len(args) != 0 {
				return s, nil, lineErr(n, "auth-user-pass takes no file argument")
			}
			authDirective = true
		case "http-proxy", "socks-proxy":
			if len(args) != 2 {
				return s, nil, lineErr(n, "%s takes host and port only", d)
			}
			if _, err := parsePort(args[1]); err != nil {
				return s, nil, lineErr(n, "%s", err.Error())
			}
		case "explicit-exit-notify":
			if len(args) > 1 || len(args) == 1 && (len(args[0]) != 1 || args[0] < "1" || args[0] > "5") {
				return s, nil, lineErr(n, "explicit-exit-notify takes an optional count 1-5")
			}
		case "tls-client":
			if len(args) != 0 {
				return s, nil, lineErr(n, "tls-client takes no arguments")
			}
		case "ncp-ciphers":
			// Deprecated alias of data-ciphers; written as data-ciphers below if that is absent.
			if len(args) != 1 {
				return s, nil, lineErr(n, "ncp-ciphers takes one cipher list")
			}
			ncp = args[0]
			continue
		case "data-ciphers":
			hasDataCiphers = true
		case "key-direction":
			if len(args) != 1 || (args[0] != "0" && args[0] != "1") {
				return s, nil, lineErr(n, "key-direction must be 0 or 1")
			}
		}
		out = append(out, strings.Join(f, " "))
	}

	if ncp != "" && !hasDataCiphers {
		out = append(out, "data-ciphers "+ncp)
	}
	for i := range s.Remotes {
		if s.Remotes[i].Proto == "" {
			s.Remotes[i].Proto = proto
		}
	}
	if len(s.Remotes) == 0 {
		return s, nil, invalid("openvpn: at least one remote is required")
	}
	if blocks["ca"] == "" {
		return s, nil, invalid("openvpn: inline <ca> is required")
	}
	_, hasCert := blocks["cert"]
	_, hasKey := blocks["key"]
	if hasCert != hasKey {
		return s, nil, invalid("openvpn: <cert> and <key> must be given together")
	}
	if up, ok := blocks["auth-user-pass"]; ok {
		parts := strings.Split(up, "\n")
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			return s, nil, invalid("openvpn: <auth-user-pass> must contain a username line and a password line")
		}
		secrets[SecretUsername] = strings.TrimSpace(parts[0])
		secrets[SecretPassword] = strings.TrimSpace(parts[1])
		if !authDirective {
			out = append(out, "auth-user-pass")
			authDirective = true
		}
	} else if authDirective {
		return s, nil, invalid("openvpn: auth-user-pass needs an inline <auth-user-pass> block with username and password")
	}
	if !hasCert && !authDirective {
		return s, nil, invalid("openvpn: no authentication: need inline <cert> and <key>, or auth-user-pass")
	}
	s.Cert, s.UserPass = hasCert, authDirective

	for name, secret := range ovpnBlocks {
		if text, ok := blocks[name]; ok && secret && name != "auth-user-pass" {
			secrets[name] = text
		}
	}
	for _, name := range []string{"ca", "cert"} {
		if text, ok := blocks[name]; ok {
			out = append(out, "<"+name+">", text, "</"+name+">")
		}
	}
	s.Config = strings.Join(out, "\n") + "\n"
	return s, secrets, nil
}

func isBlockName(d string) bool {
	_, ok := ovpnBlocks[d]
	return ok
}

// CanonicalOpenVPN reuses the importer on the public config and its detached keys.
// Only the parsed configuration and keys may reach the engine. Passwords stay on
// the management channel and are never inserted into the configuration.
func CanonicalOpenVPN(s OpenVPNSettings, secrets map[string]string) (OpenVPNSettings, map[string]string, error) {
	var b strings.Builder
	b.WriteString(s.Config)
	b.WriteByte('\n')
	keys := []string{SecretKey, SecretTLSAuth, SecretTLSCrypt, SecretTLSCryptV2}
	for _, name := range keys {
		if v := strings.TrimSpace(secrets[name]); v != "" {
			if strings.Contains(v, "</"+name+">") || strings.ContainsRune(v, '\x00') {
				return OpenVPNSettings{}, nil, invalid("openvpn: malformed secret block")
			}
			b.WriteString("<" + name + ">\n" + v + "\n</" + name + ">\n")
		}
	}
	if s.UserPass {
		for _, k := range []string{SecretUsername, SecretPassword} {
			if strings.TrimSpace(secrets[k]) == "" || strings.ContainsAny(secrets[k], "\r\n\x00") {
				return OpenVPNSettings{}, nil, invalid("openvpn: missing or invalid credentials")
			}
		}
		b.WriteString("<auth-user-pass>\nuser\npass\n</auth-user-pass>\n")
	}
	imported, err := Parse(b.String(), "stored.ovpn")
	if err != nil {
		return OpenVPNSettings{}, nil, err
	}
	parsed, ok := imported.Settings.(OpenVPNSettings)
	if !ok || parsed.UserPass != s.UserPass {
		return OpenVPNSettings{}, nil, invalid("openvpn: inconsistent settings")
	}
	for _, name := range keys {
		if imported.Secrets[name] != strings.TrimSpace(strings.ReplaceAll(secrets[name], "\r\n", "\n")) {
			return OpenVPNSettings{}, nil, invalid("openvpn: inconsistent secret block")
		}
	}
	delete(imported.Secrets, SecretUsername)
	delete(imported.Secrets, SecretPassword)
	return parsed, imported.Secrets, nil
}
