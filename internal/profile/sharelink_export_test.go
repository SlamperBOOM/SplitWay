package profile

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestExportShareRoundTrip(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(sharelinks, "valid", "*.txt"))
	if err != nil {
		t.Fatal(err)
	}
	protos := map[Protocol]bool{}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			content, _ := readSample(t, f)
			want, err := Parse(content, "")
			if err != nil {
				t.Fatal("invalid fixture")
			}
			protos[want.Protocol] = true
			checkShareRoundTrip(t, want)
		})
	}
	for _, proto := range []Protocol{VLESS, VMess, Trojan, Shadowsocks, Hysteria2} {
		if !protos[proto] {
			t.Errorf("no round trip for %s", proto)
		}
	}
}

// Existing records only have the effective settings and secrets. A user may
// have changed the name after importing a legacy link.
func TestExportShareStored(t *testing.T) {
	const password = "p%:@+ #/?&=я"
	for _, tc := range []struct {
		protocol Protocol
		settings ProxySettings
		secrets  map[string]string
	}{
		{Trojan, ProxySettings{Transport: "ws", Host: "front.example", Path: "/x?foo=a%2Bb", EarlyData: 2048}, map[string]string{SecretPassword: password}},
		{VLESS, ProxySettings{Security: "reality", SNI: "s.example", Fingerprint: "firefox", RealityPublicKey: "key-1", RealityShortID: "af", Flow: "xtls-rprx-vision"}, map[string]string{SecretUUID: "00000000-0000-4000-8000-000000000001"}},
		{VMess, ProxySettings{Security: "tls", SNI: "s.example", ALPN: []string{"h2", "http/1.1"}, Transport: "grpc", ServiceName: "a/b +#", Cipher: "auto", AlterID: 2}, map[string]string{SecretUUID: "00000000-0000-4000-8000-000000000002"}},
		{Shadowsocks, ProxySettings{Method: "aes-256-gcm"}, map[string]string{SecretPassword: password}},
		{Hysteria2, ProxySettings{Security: "tls", Insecure: true, Obfs: "salamander", SNI: "s.example", ALPN: []string{"h3"}}, map[string]string{SecretPassword: password, SecretObfsPassword: "obfs/%? #+"}},
	} {
		t.Run(string(tc.protocol), func(t *testing.T) {
			tc.settings.Server, tc.settings.Port = "2001:db8::1", 8443
			checkShareRoundTrip(t, Parsed{Protocol: tc.protocol, Name: "Профиль #1 + 20% / ?", Settings: tc.settings, Secrets: tc.secrets})
		})
	}
}

func checkShareRoundTrip(t *testing.T, want Parsed) {
	t.Helper()
	settings, err := json.Marshal(want.Settings)
	if err != nil {
		t.Fatal(err)
	}
	p := Profile{Name: want.Name, Protocol: want.Protocol, Settings: settings, PolicyID: "local-policy", FailoverProfileID: "local-failover", SubscriptionID: "local-sub", SecretRef: "local-ref"}
	uri, err := ExportShareLink(p, maps.Clone(want.Secrets))
	if err != nil || strings.Contains(uri, "local-") {
		t.Fatal("export failed or included local metadata")
	}
	got, err := Parse(uri, "")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("reimport changed protocol, name, settings or credentials")
	}
}

func TestExportShareFailsClosed(t *testing.T) {
	const base = `{"server":"s.example","port":443`
	password := map[string]string{SecretPassword: "sensitive-password"}
	for _, tc := range []struct {
		name     string
		protocol Protocol
		settings string
		secrets  map[string]string
	}{
		{"non proxy", OpenVPN, "{}", password},
		{"invalid json", Trojan, "{", password},
		{"unknown field", Trojan, base + `,"sensitive-setting":true}`, password},
		{"missing password", Trojan, base + "}", nil},
		{"invalid UUID", VLESS, base + "}", map[string]string{SecretUUID: "sensitive-uuid"}},
		{"missing obfs password", Hysteria2, base + `,"security":"tls","obfs":"salamander"}`, password},
		{"invalid method", Shadowsocks, base + `,"method":"sensitive-method"}`, password},
		{"unknown transport", Trojan, base + `,"transport":"unsupported"}`, password},
		{"lossy VMess TLS", VMess, base + `,"cipher":"auto","security":"tls","insecure":true}`, map[string]string{SecretUUID: "00000000-0000-4000-8000-000000000003"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uri, err := ExportShareLink(Profile{Name: "Lab", Protocol: tc.protocol, Settings: json.RawMessage(tc.settings)}, tc.secrets)
			if err == nil || uri != "" || strings.Contains(err.Error(), "sensitive") || strings.Contains(err.Error(), "00000000-") {
				t.Fatal("expected a safe error without partial URI or credentials")
			}
		})
	}
}
