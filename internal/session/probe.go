package session

import (
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"time"

	"customvpnclient/internal/engine"
)

// Probe verifies a connection before it is reported Connected (FR-017). It contacts only the
// exit's own resolver (Constitution VI): routes are checked by the source address Windows picks
// for a connected UDP socket, which sends nothing.
type Probe struct {
	TunPrefix netip.Prefix  // the TUN subnet: sources in it mean "through the tunnel"
	DNSPort   int           // 53 in production
	Timeout   time.Duration // DNS answer timeout, default 3 s
}

// Check returns nil when the exit resolver is reached through the TUN and answers, and every
// VPN server address is routed outside the TUN.
func (p Probe) Check(ctx context.Context, x engine.Exit) error {
	if len(x.DNS) == 0 {
		return fmt.Errorf("probe: exit has no DNS server")
	}
	dns := x.DNS[0]
	if dns.Is4() {
		if src, err := source(dns); err != nil || !p.TunPrefix.Contains(src) {
			return fmt.Errorf("probe: route to the VPN resolver does not go through the TUN (source %v, %v)", src, err)
		}
	}
	for _, s := range x.ServerIPs {
		if src, err := source(s); err == nil && p.TunPrefix.Contains(src) {
			return fmt.Errorf("probe: route to the VPN server %s goes through the TUN (loop)", s)
		}
	}
	return p.query(ctx, dns)
}

func source(dst netip.Addr) (netip.Addr, error) {
	c, err := net.Dial("udp", netip.AddrPortFrom(dst, 53).String())
	if err != nil {
		return netip.Addr{}, err
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap(), nil
}

// query sends "NS ." and waits for any reply with the same ID (even an error rcode proves the
// path works).
func (p Probe) query(ctx context.Context, dns netip.Addr) error {
	timeout := p.Timeout
	if timeout == 0 {
		timeout = 3 * time.Second
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, "udp", net.JoinHostPort(dns.String(), strconv.Itoa(p.DNSPort)))
	if err != nil {
		return fmt.Errorf("probe: %w", err)
	}
	defer c.Close()
	q := []byte{0, 0, 0x01, 0x00, 0, 1, 0, 0, 0, 0, 0, 0, 0x00, 0, 2, 0, 1} // RD, 1 question: . NS IN
	_, _ = rand.Read(q[:2])
	_ = c.SetDeadline(time.Now().Add(timeout))
	if _, err := c.Write(q); err != nil {
		return fmt.Errorf("probe: %w", err)
	}
	buf := make([]byte, 512)
	for {
		n, err := c.Read(buf)
		if err != nil {
			return fmt.Errorf("probe: no answer from the VPN resolver %s: %w", dns, err)
		}
		if n >= 12 && buf[0] == q[0] && buf[1] == q[1] && buf[2]&0x80 != 0 {
			return nil
		}
	}
}
