package profile

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// SecretUUID is the user id of a VLESS or VMess profile. Trojan, Shadowsocks and Hysteria2 use
// SecretPassword.
const SecretUUID = "uuid"

// SecretObfsPassword is the salamander obfuscation password of a Hysteria2 profile.
const SecretObfsPassword = "obfsPassword"

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func isUUID(s string) bool { return uuidRe.MatchString(s) }

// uTLS fingerprints sing-box 1.14 knows.
var fingerprints = []string{"chrome", "firefox", "edge", "safari", "360", "qq", "ios", "android", "random", "randomized"}

var vmessCiphers = []string{"auto", "none", "zero", "aes-128-cfb", "aes-128-ctr", "aes-128-gcm", "chacha20-poly1305"}

// Shadowsocks methods: AEAD and 2022 only (stream ciphers are broken). The 2022 methods need
// base64 keys of the given length.
var ssMethods = map[string]int{
	"aes-128-gcm": 0, "aes-192-gcm": 0, "aes-256-gcm": 0, "chacha20-ietf-poly1305": 0, "xchacha20-ietf-poly1305": 0,
	"2022-blake3-aes-128-gcm": 16, "2022-blake3-aes-256-gcm": 32, "2022-blake3-chacha20-poly1305": 32,
}

// parseShareLink parses one vless://, vmess://, trojan://, ss:// or hysteria2:// (hy2://) link
// (contracts/sharelinks.md).
// Error messages name parameters and values that are not secret, never the user id or password.
func parseShareLink(content, sourceName string) (Parsed, error) {
	fields := strings.Fields(content)
	if len(fields) != 1 {
		return Parsed{}, invalid("one link per import: add a list of links as a subscription")
	}
	link := fields[0]
	scheme, rest, _ := strings.Cut(link, "://")
	scheme = strings.ToLower(scheme)
	var (
		s      ProxySettings
		secret string
		name   string
		err    error
		p      Parsed
		obfsPW string
	)
	switch scheme {
	case "hysteria2", "hy2":
		p.Protocol = Hysteria2
		s, secret, obfsPW, name, err = parseHysteria2(link)
	case "vmess":
		p.Protocol = VMess
		s, secret, name, err = parseVMess(rest)
	case "ss":
		p.Protocol = Shadowsocks
		s, secret, name, err = parseSS(rest)
	default: // vless, trojan
		p.Protocol = map[string]Protocol{"vless": VLESS, "trojan": Trojan}[scheme]
		s, secret, name, err = parseURLLink(p.Protocol, link)
	}
	if err != nil {
		return Parsed{}, invalid("%s: %v", scheme, err)
	}
	key := SecretPassword
	if p.Protocol == VLESS || p.Protocol == VMess {
		key = SecretUUID
	}
	p.Settings, p.Secrets = s, map[string]string{key: secret}
	if obfsPW != "" {
		p.Secrets[SecretObfsPassword] = obfsPW
	}
	p.Name = nameFrom(sourceName, p.Protocol)
	if n := []rune(strings.TrimSpace(name)); len(n) > 0 {
		p.Name = string(n[:min(len(n), 64)])
	}
	return p, nil
}

func parseURLLink(proto Protocol, link string) (s ProxySettings, secret, name string, err error) {
	u, perr := url.Parse(link)
	if perr != nil {
		return s, "", "", errors.New("the link is not a valid URL") // perr would quote the link
	}
	if u.User != nil {
		secret = u.User.Username()
		if pw, ok := u.User.Password(); ok {
			secret += ":" + pw
		}
	}
	if s.Server, s.Port, err = hostPort(u.Hostname(), u.Port()); err != nil {
		return s, "", "", err
	}
	q := u.Query()
	defSecurity := "none"
	if proto == Trojan {
		defSecurity = "tls"
		if secret == "" {
			return s, "", "", errors.New("the password is missing")
		}
	} else {
		if !isUUID(secret) {
			return s, "", "", errors.New("the user id is not a UUID")
		}
		if e := q.Get("encryption"); e != "" && e != "none" {
			return s, "", "", fmt.Errorf("encryption %s is not supported", e)
		}
		switch f := q.Get("flow"); f {
		case "", "xtls-rprx-vision":
			s.Flow = f
		default:
			return s, "", "", fmt.Errorf("flow %s is not supported", f)
		}
	}
	if err := transportAndTLS(q, &s, defSecurity); err != nil {
		return s, "", "", err
	}
	return s, secret, u.Fragment, nil
}

// parseHysteria2 reads hysteria2://[auth@]host[:port]/?obfs=salamander&obfs-password=..&sni=..
// &insecure=1&alpn=.. (the official URI scheme). TLS is always on; the port defaults to 443.
// Port hopping (a port list or range, or mport) and certificate pinning are not supported.
func parseHysteria2(link string) (s ProxySettings, secret, obfsPW, name string, err error) {
	_, rest, _ := strings.Cut(link, "://")
	authority := rest
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		authority = rest[:i]
	}
	hp := authority[strings.LastIndex(authority, "@")+1:]
	if i := strings.LastIndex(hp, ":"); i > strings.LastIndex(hp, "]") && strings.ContainsAny(hp[i+1:], ",-") {
		return s, "", "", "", errors.New("port ranges (port hopping) are not supported")
	}
	u, perr := url.Parse(link)
	if perr != nil {
		return s, "", "", "", errors.New("the link is not a valid URL") // perr would quote the link
	}
	if u.User != nil {
		secret = u.User.Username()
		if pw, ok := u.User.Password(); ok { // userpass auth is sent as "user:pass"
			secret += ":" + pw
		}
	}
	if secret == "" {
		return s, "", "", "", errors.New("the password is missing")
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	if s.Server, s.Port, err = hostPort(u.Hostname(), port); err != nil {
		return s, "", "", "", err
	}
	q := u.Query()
	if q.Get("mport") != "" {
		return s, "", "", "", errors.New("port ranges (mport) are not supported")
	}
	if q.Get("pinSHA256") != "" {
		return s, "", "", "", errors.New("certificate pinning (pinSHA256) is not supported")
	}
	switch o := strings.ToLower(q.Get("obfs")); o {
	case "", "none":
	case "salamander":
		if obfsPW = q.Get("obfs-password"); obfsPW == "" {
			return s, "", "", "", errors.New("obfs salamander needs an obfs-password")
		}
		s.Obfs = o
	default:
		return s, "", "", "", fmt.Errorf("obfs %s is not supported", o)
	}
	s.Security, s.SNI = "tls", q.Get("sni")
	for _, a := range strings.Split(q.Get("alpn"), ",") {
		if a = strings.TrimSpace(a); a != "" {
			s.ALPN = append(s.ALPN, a)
		}
	}
	if v := strings.ToLower(q.Get("insecure")); v == "1" || v == "true" {
		s.Insecure = true
	}
	return s, secret, obfsPW, u.Fragment, nil
}

// transportAndTLS reads the Xray-style query parameters shared by VLESS, Trojan and (rebuilt
// from its JSON) VMess.
func transportAndTLS(q url.Values, s *ProxySettings, defSecurity string) error {
	switch t := strings.ToLower(q.Get("type")); t {
	case "", "tcp", "raw":
		if h := q.Get("headerType"); h != "" && h != "none" {
			return fmt.Errorf("header type %s is not supported", h)
		}
	case "ws":
		s.Transport, s.Host = "ws", q.Get("host")
		s.Path, s.EarlyData = splitEarlyData(q.Get("path"))
	case "grpc":
		s.Transport, s.ServiceName = "grpc", q.Get("serviceName")
	case "http", "h2":
		s.Transport, s.Path, s.Host = "http", q.Get("path"), q.Get("host")
	default:
		return fmt.Errorf("transport %s is not supported", t)
	}
	sec := strings.ToLower(q.Get("security"))
	if sec == "" {
		sec = defSecurity
	}
	switch sec {
	case "none":
		return nil
	case "tls", "reality":
		s.Security = sec
	default:
		return fmt.Errorf("security %s is not supported", sec)
	}
	s.SNI, s.Fingerprint = q.Get("sni"), strings.ToLower(q.Get("fp"))
	for _, a := range strings.Split(q.Get("alpn"), ",") {
		if a = strings.TrimSpace(a); a != "" {
			s.ALPN = append(s.ALPN, a)
		}
	}
	for _, k := range []string{"allowInsecure", "insecure"} {
		if v := strings.ToLower(q.Get(k)); v == "1" || v == "true" {
			s.Insecure = true
		}
	}
	if sec == "reality" {
		s.RealityPublicKey, s.RealityShortID = q.Get("pbk"), q.Get("sid")
		if s.RealityPublicKey == "" {
			return errors.New("reality needs a public key (pbk)")
		}
		if s.Fingerprint == "" {
			s.Fingerprint = "chrome" // sing-box runs Reality only with uTLS
		}
	}
	if s.Fingerprint != "" && !slices.Contains(fingerprints, s.Fingerprint) {
		return fmt.Errorf("fingerprint %s is not supported", s.Fingerprint)
	}
	return nil
}

// splitEarlyData takes Xray's "?ed=2048" off a ws path.
func splitEarlyData(path string) (string, int) {
	p, query, ok := strings.Cut(path, "?")
	if !ok {
		return path, 0
	}
	v, _ := url.ParseQuery(query)
	if ed, err := strconv.Atoi(v.Get("ed")); err == nil && ed > 0 {
		v.Del("ed")
		if rest := v.Encode(); rest != "" {
			p += "?" + rest
		}
		return p, ed
	}
	return path, 0
}

func hostPort(host, port string) (string, uint16, error) {
	if host == "" || strings.ContainsAny(host, " \t/\\@") {
		return "", 0, errors.New("the server address is missing or invalid")
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return "", 0, errors.New("the port is missing or not 1-65535")
	}
	return host, uint16(n), nil
}

// flexInt reads a VMess number that some exporters write as a string.
type flexInt int

func (f *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" {
		*f = 0
		return nil
	}
	n, err := strconv.Atoi(s)
	*f = flexInt(n)
	return err
}

func parseVMess(rest string) (s ProxySettings, secret, name string, err error) {
	b, ok := decodeBase64(rest)
	var v struct {
		Ps, Add, ID, Scy, Net, Type, Host, Path, TLS, SNI, ALPN, Fp string
		Port, Aid                                                   flexInt
	}
	if !ok || json.Unmarshal(b, &v) != nil {
		return s, "", "", errors.New("the link is not base64 JSON")
	}
	if s.Server, s.Port, err = hostPort(v.Add, strconv.Itoa(int(v.Port))); err != nil {
		return s, "", "", err
	}
	if !isUUID(v.ID) {
		return s, "", "", errors.New("the user id is not a UUID")
	}
	s.Cipher, s.AlterID = strings.ToLower(v.Scy), int(v.Aid)
	if s.Cipher == "" {
		s.Cipher = "auto"
	}
	if !slices.Contains(vmessCiphers, s.Cipher) {
		return s, "", "", fmt.Errorf("cipher %s is not supported", s.Cipher)
	}
	sec := v.TLS
	if sec == "" {
		sec = "none"
	}
	q := url.Values{"type": {v.Net}, "headerType": {v.Type}, "host": {v.Host}, "path": {v.Path},
		"serviceName": {v.Path}, "security": {sec}, "sni": {v.SNI}, "alpn": {v.ALPN}, "fp": {v.Fp}}
	if err := transportAndTLS(q, &s, "none"); err != nil {
		return s, "", "", err
	}
	return s, v.ID, v.Ps, nil
}

func parseSS(rest string) (s ProxySettings, secret, name string, err error) {
	rest, frag, _ := strings.Cut(rest, "#")
	if n, err := url.PathUnescape(frag); err == nil {
		name = n
	}
	rest, query, _ := strings.Cut(rest, "?")
	var userinfo, server string
	if at := strings.LastIndex(rest, "@"); at >= 0 { // SIP002
		userinfo, server = rest[:at], strings.TrimSuffix(rest[at+1:], "/")
		if plain, err := url.PathUnescape(userinfo); err == nil && strings.Contains(plain, ":") {
			userinfo = plain
		} else if b, ok := decodeBase64(userinfo); ok {
			userinfo = string(b)
		} else {
			return s, "", "", errors.New("the method and password cannot be read")
		}
	} else { // legacy: everything but the name in base64
		b, ok := decodeBase64(strings.TrimSuffix(rest, "/"))
		at := strings.LastIndex(string(b), "@")
		if !ok || at < 0 {
			return s, "", "", errors.New("the link cannot be read")
		}
		userinfo, server = string(b[:at]), string(b[at+1:])
	}
	if v, _ := url.ParseQuery(query); v.Get("plugin") != "" {
		return s, "", "", errors.New("plugins are not supported")
	}
	host, port, herr := net.SplitHostPort(server)
	if herr != nil {
		return s, "", "", errors.New("the server address is missing or invalid")
	}
	if s.Server, s.Port, err = hostPort(host, port); err != nil {
		return s, "", "", err
	}
	method, password, _ := strings.Cut(userinfo, ":")
	s.Method = strings.ToLower(method)
	keyLen, ok := ssMethods[s.Method]
	if !ok {
		return s, "", "", fmt.Errorf("method %s is not supported", s.Method)
	}
	if password == "" {
		return s, "", "", errors.New("the password is missing")
	}
	if keyLen > 0 {
		for _, k := range strings.Split(password, ":") { // multi-user: server key, then user key
			if b, err := base64.StdEncoding.DecodeString(k); err != nil || len(b) != keyLen {
				return s, "", "", fmt.Errorf("method %s needs a base64 key of %d bytes", s.Method, keyLen)
			}
		}
	}
	return s, password, name, nil
}

// decodeBase64 accepts standard or URL-safe base64, padded or not.
func decodeBase64(s string) ([]byte, bool) {
	s = strings.TrimSpace(s)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, true
		}
	}
	return nil, false
}
