package linux

import (
	"context"
	"net/netip"
	"strings"
	"testing"
)

func TestOpenVPNSupervision(t *testing.T) {
	raw := "client\ndev tun\nremote example.org 1194\nverb 8\nroute 1.1.1.1 0.0.0.0\n<ca>\nTEST CA\n</ca>\n<auth-user-pass>\nlab\nsynthetic-only\n</auth-user-pass>\n"
	p, values, e := ParseProfile(raw, "")
	if e != nil {
		t.Fatal(e)
	}
	cfg, ips, e := openVPNInput(t.Context(), p, values, func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("203.0.113.1")}, nil
	})
	if e != nil || len(ips) != 1 || !strings.Contains(cfg, "remote 203.0.113.1 1194") || strings.Contains(cfg, "dev ") || strings.Contains(cfg, "verb ") || strings.Contains(cfg, "route ") || !strings.Contains(cfg, "<auth-user-pass>") {
		t.Fatal("untrusted supervisor options")
	}
	addrs, dns := openVPNAddresses("received 'PUSH_REPLY,route 10.1.1.0,dhcp-option DNS 10.7.0.1,ifconfig 10.7.0.2 255.255.255.0,ifconfig-ipv6 fd01::2/64 fd01::1'")
	x, err := vpnExit(ips, dns, addrs)
	if err != nil || x.DNS[0].String() != "10.7.0.1" || !x.HasIPv6 || x.Subnets[0].String() != "10.7.0.0/24" {
		t.Fatal("bad pushed configuration")
	}
	p, values, e = ParseProfile(strings.Replace(raw, "TEST CA", "TEST CA\n</ca> # truncated\nup malicious", 1), "")
	if e == nil {
		_, _, e = openVPNInput(t.Context(), p, values, func(context.Context, string) ([]netip.Addr, error) { return ips, nil })
		if e == nil {
			t.Fatal("ambiguous block delimiter")
		}
	}
}
