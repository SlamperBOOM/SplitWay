package profile

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/url"
	"reflect"
	"strconv"
	"strings"
)

// ErrUnshareable never includes a credential, settings or parser diagnostics.
var ErrUnshareable = errors.New("cannot represent this profile as a share link")

// ExportShareLink serializes only the active outbound. Re-parse before
// releasing the URI: a new field or a lossy format must fail closed.
func ExportShareLink(p Profile, secrets map[string]string) (string, error) {
	var s ProxySettings
	if !p.Protocol.IsProxy() || Validate(p, secrets) != nil || json.Unmarshal(p.Settings, &s) != nil {
		return "", ErrUnshareable
	}
	uri := proxyLink(p.Protocol, p.Name, s, secrets)
	parsed, err := Parse(uri, "")
	if err != nil || parsed.Protocol != p.Protocol || parsed.Name != p.Name || !maps.Equal(parsed.Secrets, secrets) || !reflect.DeepEqual(parsed.Settings, s) {
		return "", ErrUnshareable
	}
	return uri, nil
}

func proxyLink(proto Protocol, name string, s ProxySettings, secrets map[string]string) string {
	addr := net.JoinHostPort(s.Server, strconv.Itoa(int(s.Port)))
	password := secrets[SecretPassword]
	path := s.Path
	if s.Transport == "ws" && s.EarlyData > 0 {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		path += sep + "ed=" + strconv.Itoa(s.EarlyData)
	}
	alpn := strings.Join(s.ALPN, ",")
	switch proto {
	case Shadowsocks:
		// SIP002 uses plain escaped userinfo for AEAD-2022.
		auth := base64.RawURLEncoding.EncodeToString([]byte(s.Method + ":" + password))
		if strings.HasPrefix(s.Method, "2022-") {
			auth = url.UserPassword(s.Method, password).String()
		}
		return "ss://" + auth + "@" + addr + "#" + url.PathEscape(name)
	case VMess:
		if s.Transport == "grpc" {
			path = s.ServiceName
		}
		transport := s.Transport
		if transport == "" {
			transport = "tcp"
		}
		b, _ := json.Marshal(map[string]any{
			"v": "2", "ps": name, "add": s.Server, "port": s.Port, "id": secrets[SecretUUID],
			"scy": s.Cipher, "aid": s.AlterID, "net": transport, "type": "none", "host": s.Host,
			"path": path, "tls": s.Security, "sni": s.SNI, "alpn": alpn, "fp": s.Fingerprint,
		})
		return "vmess://" + base64.StdEncoding.EncodeToString(b)
	}

	q := url.Values{}
	set := func(key, value string) {
		if value != "" {
			q.Set(key, value)
		}
	}
	set("sni", s.SNI)
	set("alpn", alpn)
	if proto == Hysteria2 {
		set("obfs", s.Obfs)
		set("obfs-password", secrets[SecretObfsPassword])
		if s.Insecure {
			q.Set("insecure", "1")
		}
	} else {
		if proto == VLESS {
			password = secrets[SecretUUID]
			q.Set("encryption", "none")
			set("flow", s.Flow)
		}
		security := s.Security
		if security == "" {
			security = "none"
		} // Trojan defaults to TLS.
		q.Set("security", security)
		set("type", s.Transport)
		set("host", s.Host)
		set("path", path)
		set("serviceName", s.ServiceName)
		set("fp", s.Fingerprint)
		set("pbk", s.RealityPublicKey)
		set("sid", s.RealityShortID)
		if s.Insecure {
			q.Set("allowInsecure", "1")
		}
	}
	return (&url.URL{Scheme: string(proto), Host: addr, User: url.User(password), RawQuery: q.Encode(), Fragment: name}).String()
}
