package session

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"customvpnclient/internal/engine"
)

// dnsServer answers queries on 127.0.0.1 with a header-only reply after ignoring the first
// `skip` ones; skip < 0 never answers.
func dnsServer(t *testing.T, skip int) int {
	t.Helper()
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, err := c.ReadFrom(buf)
			if err != nil {
				return
			}
			if skip != 0 {
				skip--
				continue
			}
			if n >= 12 {
				reply := append([]byte{}, buf[:n]...)
				reply[2] |= 0x80 // QR: response
				_, _ = c.WriteTo(reply, addr)
			}
		}
	}()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func exitFor(dns, server string) engine.Exit {
	return engine.Exit{Interface: "x", DNS: []netip.Addr{netip.MustParseAddr(dns)}, ServerIPs: []netip.Addr{netip.MustParseAddr(server)}}
}

func TestProbe(t *testing.T) {
	loop := netip.MustParsePrefix("127.0.0.0/8") // stands in for the TUN subnet
	ok := dnsServer(t, 0)
	silent := dnsServer(t, -1)
	late := dnsServer(t, 1) // a tunnel that drops the first query
	cases := []struct {
		name    string
		p       Probe
		x       engine.Exit
		wantErr string
	}{
		{"healthy", Probe{TunPrefix: loop, DNSPort: ok}, exitFor("127.0.0.1", "192.0.2.1"), ""},
		{"dns not via tun", Probe{TunPrefix: netip.MustParsePrefix("198.18.0.0/30"), DNSPort: ok, Timeout: 100 * time.Millisecond}, exitFor("127.0.0.1", "192.0.2.1"), "does not go through the TUN"},
		{"server via tun", Probe{TunPrefix: loop, DNSPort: ok}, exitFor("127.0.0.1", "127.0.0.9"), "goes through the TUN"},
		{"no dns answer", Probe{TunPrefix: loop, DNSPort: silent, Timeout: 300 * time.Millisecond}, exitFor("127.0.0.1", "192.0.2.1"), "after 3 tries"},
		{"answer on second try", Probe{TunPrefix: loop, DNSPort: late, Timeout: 300 * time.Millisecond}, exitFor("127.0.0.1", "192.0.2.1"), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.p.Check(context.Background(), tc.x)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
		})
	}
}
