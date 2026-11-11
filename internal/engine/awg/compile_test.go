package awg

import (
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

func TestBuildConf(t *testing.T) {
	s, sec := sample(t)
	conf, err := BuildConf(s, sec)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"[Interface]", "Table = off", "PrivateKey = " + sec[profile.SecretPrivateKey],
		"HeaderProtectionKey = " + sec[profile.SecretHeaderKey], "Jc = 4", "Jmin = 10", "Jmax = 50",
		"S3 = 12", "H4 = 4", "I1 = <r 2>", "RekeyAfterTime = 100-120", "RandomTrailers = on", "DisableCookies = on",
		"[Peer]", "PresharedKey = " + sec[profile.SecretPresharedKey], "Endpoint = 198.51.100.77:41287",
		"AllowedIPs = 0.0.0.0/0\r\n", "PersistentKeepalive = 25-35",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("conf lacks %q", want)
		}
	}
	// The platform layer owns DNS (contract rule 4).
	if strings.Contains(conf, "DNS") {
		t.Error("conf sets DNS")
	}
	again, _ := BuildConf(s, sec)
	if again != conf {
		t.Error("output is not deterministic")
	}
}

func TestBuildConfIPv6(t *testing.T) {
	s, sec := sample(t)
	s.Address = append(s.Address, netip.MustParsePrefix("fd00:8::5/128"))
	conf, err := BuildConf(s, sec)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(conf, "AllowedIPs = 0.0.0.0/0, ::/0\r\n") || !strings.Contains(conf, "Address = 10.8.1.5/32, fd00:8::5/128") {
		t.Errorf("exit with an IPv6 address must route ::/0:\n%s", conf)
	}
}

func TestBuildConfIPv6Endpoint(t *testing.T) {
	s, sec := sample(t)
	s.Peer.Endpoint = profile.Endpoint{Host: "2001:db8::10", Port: 443}
	conf, _ := BuildConf(s, sec)
	if !strings.Contains(conf, "Endpoint = [2001:db8::10]:443") {
		t.Errorf("IPv6 endpoint not bracketed:\n%s", conf)
	}
}

// Stored settings are re-validated, so a tampered store cannot pass bad values to the engine.
func TestBuildConfRejectsTampered(t *testing.T) {
	for name, mut := range map[string]func(*profile.AWGSettings, map[string]string){
		"Jc 0":           func(s *profile.AWGSettings, _ map[string]string) { s.Obfuscation["Jc"] = "0" },
		"Jmin >= Jmax":   func(s *profile.AWGSettings, _ map[string]string) { s.Obfuscation["Jmin"] = "60" },
		"Jmax 1280":      func(s *profile.AWGSettings, _ map[string]string) { s.Obfuscation["Jmax"] = "1280" },
		"bad range":      func(s *profile.AWGSettings, _ map[string]string) { s.Obfuscation["RekeyTimeout"] = "9-3" },
		"newline inject": func(s *profile.AWGSettings, _ map[string]string) { s.Obfuscation["I1"] = "x\nPostUp = evil" },
		"unknown key":    func(s *profile.AWGSettings, _ map[string]string) { s.Obfuscation["PostUp"] = "evil" },
		"no private key": func(_ *profile.AWGSettings, m map[string]string) { delete(m, profile.SecretPrivateKey) },
		"bad public key": func(s *profile.AWGSettings, _ map[string]string) { s.Peer.PublicKey = "x" },
	} {
		s, sec := sample(t)
		// deep copy the map so cases do not leak into each other
		b, _ := json.Marshal(s)
		var c profile.AWGSettings
		_ = json.Unmarshal(b, &c)
		mut(&c, sec)
		if _, err := BuildConf(c, sec); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
