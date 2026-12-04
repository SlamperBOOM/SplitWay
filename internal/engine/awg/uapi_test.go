package awg

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"os"
	"strings"
	"testing"

	"customvpnclient/internal/profile"
)

// sample imports the AWG 3.1 test profile, as the service would have stored it.
func sample(t *testing.T) (profile.AWGSettings, map[string]string) {
	t.Helper()
	b, err := os.ReadFile("../../../tests/testdata/profiles/valid/awg31-amnezia.conf")
	if err != nil {
		t.Fatal(err)
	}
	p, err := profile.Parse(string(b), "x.conf")
	if err != nil {
		t.Fatal(err)
	}
	return p.Settings.(profile.AWGSettings), p.Secrets
}

func hexOf(t *testing.T, b64 string) string {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

var testEndpoint = netip.MustParseAddrPort("198.51.100.77:41287")

func TestBuildUAPI(t *testing.T) {
	s, sec := sample(t)
	u, err := BuildUAPI(s, sec, testEndpoint)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"private_key=" + hexOf(t, sec[profile.SecretPrivateKey]),
		"jc=4", "jmin=10", "jmax=50", "s1=12", "s2=12", "s3=12", "s4=12",
		"h1=1", "h2=2", "h3=3", "h4=4",
		"i1=<r 2><b 0x858000010001000000000669636c6f756403636f6d0000010001>",
		"rekey_after_time=100-120", "rekey_timeout=3-7", "reject_after_time=150-180",
		"keepalive_timeout=5-15", "max_handshake_attempts=15-20",
		"random_trailers=true", "disable_cookies=true",
		"header_protection_key=" + hexOf(t, sec[profile.SecretHeaderKey]),
		"replace_peers=true",
		"public_key=" + hexOf(t, s.Peer.PublicKey),
		"preshared_key=" + hexOf(t, sec[profile.SecretPresharedKey]),
		"endpoint=198.51.100.77:41287",
		"persistent_keepalive_interval=25-35",
		"replace_allowed_ips=true",
		"allowed_ip=0.0.0.0/0",
	}, "\n") + "\n"
	if u != want {
		t.Errorf("UAPI mismatch\n got:\n%s\nwant:\n%s", u, want)
	}
	// Address, MTU and DNS are not UAPI (set on the adapter / returned in Exit).
	for _, bad := range []string{"address", "dns", "mtu", "table", "1.1.1.1"} {
		if strings.Contains(strings.ToLower(u), bad) {
			t.Errorf("UAPI contains %q", bad)
		}
	}
	if again, _ := BuildUAPI(s, sec, testEndpoint); again != u {
		t.Error("output is not deterministic")
	}
}

func TestBuildUAPIPlainWireGuard(t *testing.T) {
	s, sec := sample(t)
	s.Obfuscated, s.Obfuscation = false, nil
	delete(sec, profile.SecretHeaderKey)
	delete(sec, profile.SecretPresharedKey)
	s.Peer.PersistentKeepalive = ""
	u, err := BuildUAPI(s, sec, testEndpoint)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"jc=", "header_protection_key", "preshared_key", "persistent_keepalive_interval"} {
		if strings.Contains(u, bad) {
			t.Errorf("plain WireGuard UAPI contains %q:\n%s", bad, u)
		}
	}
}

func TestBuildUAPISwitchOff(t *testing.T) {
	s, sec := sample(t)
	s.Obfuscation["RandomTrailers"] = "off"
	u, _ := BuildUAPI(s, sec, testEndpoint)
	if !strings.Contains(u, "random_trailers=false\n") {
		t.Errorf("off not mapped to false:\n%s", u)
	}
}

func TestBuildUAPIIPv6(t *testing.T) {
	s, sec := sample(t)
	s.Address = append(s.Address, netip.MustParsePrefix("fd00:8::5/128"))
	u, err := BuildUAPI(s, sec, netip.MustParseAddrPort("[2001:db8::10]:443"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(u, "allowed_ip=0.0.0.0/0\nallowed_ip=::/0\n") {
		t.Errorf("exit with an IPv6 address must route ::/0:\n%s", u)
	}
	if !strings.Contains(u, "endpoint=[2001:db8::10]:443\n") {
		t.Errorf("IPv6 endpoint not bracketed:\n%s", u)
	}
}

// Stored settings are re-validated, so a tampered store cannot pass bad values to the engine.
func TestBuildUAPIRejectsTampered(t *testing.T) {
	for name, mut := range map[string]func(*profile.AWGSettings, map[string]string){
		"Jc 0":           func(s *profile.AWGSettings, _ map[string]string) { s.Obfuscation["Jc"] = "0" },
		"Jmin >= Jmax":   func(s *profile.AWGSettings, _ map[string]string) { s.Obfuscation["Jmin"] = "60" },
		"Jmax 1280":      func(s *profile.AWGSettings, _ map[string]string) { s.Obfuscation["Jmax"] = "1280" },
		"bad range":      func(s *profile.AWGSettings, _ map[string]string) { s.Obfuscation["RekeyTimeout"] = "9-3" },
		"newline inject": func(s *profile.AWGSettings, _ map[string]string) { s.Obfuscation["I1"] = "x\nprivate_key=00" },
		"unknown key":    func(s *profile.AWGSettings, _ map[string]string) { s.Obfuscation["PostUp"] = "evil" },
		"no private key": func(_ *profile.AWGSettings, m map[string]string) { delete(m, profile.SecretPrivateKey) },
		"bad public key": func(s *profile.AWGSettings, _ map[string]string) { s.Peer.PublicKey = "x" },
		"bad keepalive":  func(s *profile.AWGSettings, _ map[string]string) { s.Peer.PersistentKeepalive = "5\nremove=true" },
	} {
		s, sec := sample(t)
		// deep copy the map so cases do not leak into each other
		b, _ := json.Marshal(s)
		var c profile.AWGSettings
		_ = json.Unmarshal(b, &c)
		mut(&c, sec)
		if _, err := BuildUAPI(c, sec, testEndpoint); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
