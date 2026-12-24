package linux

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"splitway/internal/profile"
)

func TestAllProfileFormatsSurviveServiceBoundary(t *testing.T) {
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 32)))
	wg := "[Interface]\nAddress = 10.77.1.2/24, fd20::2/64\nDNS = 10.77.1.1\nPrivateKey = " + key + "\n[Peer]\nPublicKey = " + key + "\nAllowedIPs = 0.0.0.0/0, ::/0\nEndpoint = 192.0.2.1:51820\n"
	vm := base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf(`{"v":"2","add":"example.org","port":443,"id":"%s","scy":"auto","aid":"0","net":"ws","tls":"tls","path":"/ws"}`, sampleUUID)))
	for _, tc := range []struct {
		name, raw string
		protocol  profile.Protocol
	}{
		{"WireGuard", wg, profile.AmneziaWG},
		{"AmneziaWG", strings.Replace(wg, "[Peer]", "Jc = 4\nJmin = 18\nJmax = 45\n[Peer]", 1), profile.AmneziaWG},
		{"OpenVPN", "client\ndev tun\nremote example.org 1194\n<ca>\nTEST CA\n</ca>\n<auth-user-pass>\nlab\nsynthetic-only\n</auth-user-pass>\n", profile.OpenVPN},
		{"VLESS", sampleLink, profile.VLESS},
		{"VMess", "vmess://" + vm, profile.VMess},
		{"Trojan", "trojan://synthetic-only@example.org:443?security=tls", profile.Trojan},
		{"SS", "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:synthetic-only")) + "@example.org:8080", profile.Shadowsocks},
		{"SS2022", "ss://2022-blake3-aes-256-gcm:" + strings.ReplaceAll(key, "=", "%3D") + "@example.org:8080", profile.Shadowsocks},
		{"Hysteria2", "hy2://synthetic-only@example.org:443?sni=example.org&obfs=salamander&obfs-password=test-2", profile.Hysteria2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, values, err := ParseProfile(tc.raw, "fixture")
			if err != nil || p.Protocol != tc.protocol {
				t.Fatalf("import %s failed: %v", tc.name, err)
			}
			raw, err := RenderProfile(p, values)
			if err != nil {
				t.Fatal(err)
			}
			next, actual, err := ParseProfile(raw, "")
			if err != nil || next.Protocol != p.Protocol || next.Server() != p.Server() || !reflect.DeepEqual(actual, values) {
				t.Fatalf("IPC changed %s", tc.name)
			}
			if p.Protocol == profile.AmneziaWG {
				var s profile.AWGSettings
				if json.Unmarshal(next.Settings, &s) != nil || len(s.DNS) != 1 || s.DNS[0] != netip.MustParseAddr("10.77.1.1") || len(s.Address) != 2 {
					t.Fatal("interface configuration lost")
				}
			}
		})
	}
}

func TestRefuseUnsafeImports(t *testing.T) {
	for _, raw := range []string{"", sampleLink + "&allowInsecure=1\n" + sampleLink, "client\nup /tmp/run\nremote example.org 1194", "[Interface]\nPostUp = bad", strings.Replace(sampleLink, "tls", "none", 1), "hy2://synthetic-only@example.org:443?insecure=1"} {
		if _, _, err := ParseProfile(raw, ""); err == nil || strings.Contains(err.Error(), "synthetic-only") {
			t.Fatal("bad profile accepted or echoed")
		}
	}
}
