package main

import (
	"strings"
	"testing"
)

func TestLooksLikeProfile(t *testing.T) {
	for _, c := range []struct {
		name string
		text string
		want bool
	}{
		{"vpn link", "vpn://AAAAeJzLSM3JyQcABiwCFQ", true},
		{"vpn link with spaces", "  VPN://AAAA\n", true},
		{"wireguard config", qrAWG, true},
		{"openvpn config", "client\ndev tun\nproto udp\nremote 203.0.113.5 1194\n", true},
		{"openvpn config with CRLF", "client\r\nremote vpn.example.com 443 tcp\r\n", true},
		{"empty", "", false},
		{"blank", " \n\t", false},
		{"not UTF-8", "[Interface]\xff\xfe", false},
		{"over 1 MiB", "[Interface]\n" + strings.Repeat("#", 1<<20), false},
		{"prose", "Let's meet at the client office; it is remote from the city.", false},
		{"client only", "client\ndev tun\n", false},
		{"remote only", "remote 203.0.113.5 1194\n", false},
		{"vless", "vless://00000000-0000-0000-0000-000000000000@203.0.113.5:443?security=reality#x", true},
		{"ss", " SS://YWVzLTI1Ni1nY206cGFzcw@203.0.113.5:8388#x\n", true},
		{"trojan", "trojan://pw@203.0.113.5:443#x", true},
		{"vmess", "vmess://eyJ2IjoiMiJ9", true},
		{"two links", "trojan://pw@203.0.113.5:443#x\ntrojan://pw@203.0.113.6:443#y", false},
		{"link in prose", "see vless://x@203.0.113.5:443 for details", false},
		{"hysteria2", "hysteria2://pw@203.0.113.5:443#x", false},
		{"happ", "happ://crypt3/AAAA", false},
	} {
		if got := looksLikeProfile(c.text); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestClipboardDismiss(t *testing.T) {
	v := &VPN{}
	if !v.offerable(qrAWG) {
		t.Fatal("a config is not offered")
	}
	v.dismiss(qrAWG)
	if v.offerable(qrAWG) {
		t.Fatal("dismissed content offered again")
	}
	if !v.offerable(qrAWG + "\n# changed") {
		t.Fatal("other content not offered")
	}
}
