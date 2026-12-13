package openvpn

import (
	"strings"
	"testing"

	"splitway/internal/profile"
)

func TestBuildConfigUsesCanonicalImport(t *testing.T) {
	s := settings()
	s.Config += "route 192.0.2.0 255.255.255.0\nredirect-gateway def1\nncp-ciphers AES-256-GCM\n"
	cfg, err := BuildConfig(s, map[string]string{profile.SecretKey: "TESTKEY"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(cfg, "route ") || strings.Contains(cfg, "redirect-gateway") || !strings.Contains(cfg, "data-ciphers AES-256-GCM") || !strings.Contains(cfg, "<key>\nTESTKEY\n</key>") {
		t.Fatal("launch config differs from the canonical import")
	}
}
