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
	"customvpnclient/internal/platform/windows"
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
		// sing-box creates the TUN first and its routes a moment later (lab 2026-11-28), so the
		// route may need a few hundred milliseconds to appear.
		deadline := time.Now().Add(probeAttempts * p.timeout())
		for {
			src, err := source(dns)
			if err == nil && p.TunPrefix.Contains(src) {
				break
			}
			if time.Now().After(deadline) || ctx.Err() != nil {
				return fmt.Errorf("probe: route to the VPN resolver does not go through the TUN (source %v, %v)", src, err)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	for _, s := range x.ServerIPs {
		if src, err := source(s); err == nil && p.TunPrefix.Contains(src) {
			return fmt.Errorf("probe: route to the VPN server %s goes through the TUN (loop)", s)
		}
	}
	return p.query(ctx, &net.Dialer{}, dns)
}

// Exit returns nil when the exit's resolver answers through the exit adapter itself, before any
// data plane exists. Engines such as AmneziaWG report "up" without a handshake; this keeps a dead
// exit from swallowing traffic during reconnect attempts with the kill switch off.
func (p Probe) Exit(ctx context.Context, x engine.Exit) error {
	if len(x.DNS) == 0 {
		return fmt.Errorf("probe: exit has no DNS server")
	}
	bind, err := windows.BindControl(x.Interface)
	if err != nil {
		return fmt.Errorf("probe: %w", err)
	}
	d := &net.Dialer{Control: bind}
	// A fresh AmneziaWG adapter refuses sends for a moment ("unreachable host", lab us5 V11):
	// dial errors return at once and are retried; a silent resolver uses up the deadline itself.
	deadline := time.Now().Add(probeAttempts * p.timeout())
	for {
		err := p.query(ctx, d, x.DNS[0])
		if err == nil || time.Now().After(deadline) || ctx.Err() != nil {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func source(dst netip.Addr) (netip.Addr, error) {
	c, err := net.Dial("udp", netip.AddrPortFrom(dst, 53).String())
	if err != nil {
		return netip.Addr{}, err
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap(), nil
}

// probeAttempts covers a tunnel that is up but not yet passing data (OpenVPN DCO right after
// CONNECTED, lab 2026-11-28); UDP queries are simply resent, as resolvers do.
const probeAttempts = 3

// query sends "NS ." and waits for any reply with the same ID (even an error rcode proves the
// path works).
func (p Probe) timeout() time.Duration {
	if p.Timeout == 0 {
		return 2 * time.Second
	}
	return p.Timeout
}

func (p Probe) query(ctx context.Context, d *net.Dialer, dns netip.Addr) error {
	timeout := p.timeout()
	c, err := d.DialContext(ctx, "udp", net.JoinHostPort(dns.String(), strconv.Itoa(p.DNSPort)))
	if err != nil {
		return fmt.Errorf("probe: %w", err)
	}
	defer c.Close()
	q := []byte{0, 0, 0x01, 0x00, 0, 1, 0, 0, 0, 0, 0, 0, 0x00, 0, 2, 0, 1} // RD, 1 question: . NS IN
	_, _ = rand.Read(q[:2])
	buf := make([]byte, 512)
	for attempt := 1; ; attempt++ {
		_ = c.SetDeadline(time.Now().Add(timeout))
		if _, err := c.Write(q); err != nil {
			return fmt.Errorf("probe: %w", err)
		}
		for {
			n, err := c.Read(buf)
			if err != nil {
				if attempt < probeAttempts && ctx.Err() == nil {
					break // resend
				}
				return fmt.Errorf("probe: no answer from the VPN resolver %s after %d tries: %w", dns, attempt, err)
			}
			if n >= 12 && buf[0] == q[0] && buf[1] == q[1] && buf[2]&0x80 != 0 {
				return nil
			}
		}
	}
}
