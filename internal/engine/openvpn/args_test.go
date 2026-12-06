package openvpn

import (
	"net/netip"
	"slices"
	"strings"
	"testing"

	"customvpnclient/internal/profile"
)

const ca = "-----BEGIN CERTIFICATE-----\nMIIBszCCAVmgAwIBAgIUTESTONLY\n-----END CERTIFICATE-----"

func settings() profile.OpenVPNSettings {
	return profile.OpenVPNSettings{
		Config:  "client\ndev tun\nproto udp\nremote vpn.example.com 1194\nnobind\n<ca>\n" + ca + "\n</ca>\n<cert>\n" + ca + "\n</cert>\n",
		Remotes: []profile.Remote{{Host: "vpn.example.com", Port: 1194, Proto: "udp"}},
		Cert:    true,
	}
}

func TestArgs(t *testing.T) {
	a := Args(`C:\ProgramData\CustomVPNClient\run\ovpn.conf`, 49152, `C:\ProgramData\CustomVPNClient\run\mgmt.pw`, `C:\ProgramData\CustomVPNClient\run\ovpn.log`)
	joined := strings.Join(a, " ")
	for _, want := range []string{
		"--route-nopull", "--pull-filter ignore redirect-gateway", "--windows-driver ovpn-dco",
		"--dev-node CustomVPNClient-OpenVPN",
		"--management 127.0.0.1 49152", "--management-hold", "--management-query-passwords", "--verb 3",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("args lack %q: %s", want, joined)
		}
	}
	if DCOAdapter != "CustomVPNClient-OpenVPN" {
		t.Errorf("DCOAdapter = %q; the client must use its own adapter (002 FR-005)", DCOAdapter)
	}
	if i := slices.Index(a, "--management"); i < 0 || a[i+1] != "127.0.0.1" {
		t.Error("management must bind to 127.0.0.1")
	}
	if !slices.Contains(a, `C:\ProgramData\CustomVPNClient\run\mgmt.pw`) {
		t.Error("management interface without a password file")
	}
}

func TestBuildConfigAddsSecretsAndRevalidates(t *testing.T) {
	sec := map[string]string{
		profile.SecretKey:        "-----BEGIN PRIVATE KEY-----\nKEYDATA\n-----END PRIVATE KEY-----",
		profile.SecretTLSCryptV2: "-----BEGIN OpenVPN tls-crypt-v2 client key-----\nTCV2\n-----END OpenVPN tls-crypt-v2 client key-----",
	}
	s := settings()
	cfg, err := BuildConfig(s, sec)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<key>\n", "KEYDATA", "<tls-crypt-v2>\n", "TCV2"} {
		if !strings.Contains(cfg, want) {
			t.Errorf("config lacks %q", want)
		}
	}
	// Credentials never go into the file: they are sent over the management interface.
	sec[profile.SecretUsername], sec[profile.SecretPassword] = "alice", "s3cr3t"
	s.UserPass = true
	s.Config = strings.Replace(s.Config, "nobind", "nobind\nauth-user-pass", 1)
	cfg, err = BuildConfig(s, sec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(cfg, "s3cr3t") || strings.Contains(cfg, "alice") || strings.Contains(cfg, "<auth-user-pass>") {
		t.Fatal("credentials written to the config file")
	}
}

func TestBuildConfigRejectsTamperedSettings(t *testing.T) {
	for _, bad := range []string{"up C:\\evil.bat", "script-security 2", "log C:\\x.log", "config other.ovpn", "plugin x.dll"} {
		s := settings()
		s.Config = strings.Replace(s.Config, "nobind", "nobind\n"+bad, 1)
		if _, err := BuildConfig(s, map[string]string{profile.SecretKey: "k"}); err == nil {
			t.Errorf("stored config with %q accepted", bad)
		}
	}
}

func TestParseMgmt(t *testing.T) {
	cases := map[string]mgmtEvent{
		">STATE:1794428126,CONNECTED,SUCCESS,10.8.0.2,203.0.113.5,64630,,,fd42::2": {kind: evConnected, remote: "203.0.113.5"},
		">STATE:1794428126,RECONNECTING,ping-restart,,,,,":                         {kind: evDown, reason: "ping-restart"},
		">STATE:1794428126,EXITING,SIGTERM,,,,,":                                   {kind: evDown, reason: "SIGTERM"},
		">STATE:1794428126,WAIT,,,,,,":                                             {kind: evNone},
		">BYTECOUNT:4262,9950":                                                     {kind: evBytes, in: 4262, out: 9950},
		">PASSWORD:Need 'Auth' username/password":                                  {kind: evNeedAuth},
		">PASSWORD:Verification Failed: 'Auth'":                                    {kind: evAuthFailed},
		">HOLD:Waiting for hold release:0":                                         {kind: evHold},
		">FATAL:Cannot open TUN/TAP dev":                                           {kind: evFatal, reason: "Cannot open TUN/TAP dev"},
		"ENTER PASSWORD:":                                                          {kind: evPasswordPrompt},
		"SUCCESS: password is correct":                                             {kind: evPasswordOK},
		"SUCCESS: real-time state notification set to ON":                          {kind: evNone},
	}
	for line, want := range cases {
		if got := parseMgmt(line); got != want {
			t.Errorf("parseMgmt(%q) = %+v, want %+v", line, got, want)
		}
	}
}

func TestParsePushReply(t *testing.T) {
	log := "2026-11-11 23:15:26 PUSH: Received control message: 'PUSH_REPLY,tun-ipv6,dhcp-option DNS 94.140.14.14,dhcp-option DNS 94.140.15.15,dhcp-option DNS 2a10:50c0::ad1:ff,redirect-gateway def1 bypass-dhcp,route-gateway 10.8.0.1,ifconfig-ipv6 fd42:42:42:42::2/112 fd42:42:42:42::1,ifconfig 10.8.0.2 255.255.255.0,peer-id 3'\n"
	dns, v6 := parsePushReply(log)
	want := []netip.Addr{netip.MustParseAddr("94.140.14.14"), netip.MustParseAddr("94.140.15.15"), netip.MustParseAddr("2a10:50c0::ad1:ff")}
	if !slices.Equal(dns, want) || !v6 {
		t.Fatalf("dns=%v v6=%v", dns, v6)
	}
	dns, v6 = parsePushReply("PUSH: Received control message: 'PUSH_REPLY,ifconfig 10.8.0.2 255.255.255.0'")
	if len(dns) != 0 || v6 {
		t.Fatalf("no DNS/IPv6 pushed: dns=%v v6=%v", dns, v6)
	}
}
