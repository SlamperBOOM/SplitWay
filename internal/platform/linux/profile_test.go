package linux

import (
	"encoding/json"
	"strings"
	"testing"

	"splitway/internal/profile"
)

const sampleUUID = "12345678-1234-1234-1234-123456789abc"
const sampleLink = "vless://" + sampleUUID + "@example.org:443?security=tls#Laptop"

func TestParseVLESS(t *testing.T) {
	p, s, err := ParseVLESS(sampleLink + "\n")
	if err != nil || p.Protocol != profile.VLESS || p.Name != "Laptop" || p.Server() != "example.org:443" || s[profile.SecretUUID] != sampleUUID || p.KillSwitch {
		t.Fatal("valid VLESS link rejected or metadata incorrect")
	}
	b, _ := json.Marshal(p)
	if strings.Contains(string(b), sampleUUID) {
		t.Fatal("secret in profile metadata")
	}
	for _, bad := range []string{
		strings.Replace(sampleLink, "tls", "none", 1),
		strings.Replace(sampleLink, "?security=tls", "", 1),
		"", "vless://bad@example.org:443", "trojan://" + sampleUUID + "@example.org:443", sampleLink + "\n" + sampleLink, strings.Replace(sampleLink, "tls", "tls&allowInsecure=1", 1), sampleLink + strings.Repeat("x", profile.MaxImportSize)} {
		if _, _, err := ParseVLESS(bad); err == nil || strings.Contains(err.Error(), sampleUUID) {
			t.Fatal("invalid import accepted or exposed a credential")
		}
	}
}
