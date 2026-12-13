package session

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"splitway/internal/engine"
	"splitway/internal/engine/singbox"
	"splitway/internal/platform/windows"
	"splitway/internal/policy"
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
	if len(x.Outbound) != 0 {
		return p.CheckProxy(ctx, x)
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

// TunnelLookup fixes both the outgoing adapter and the numeric DNS destination.
// Even if the TUN disappears, a retry cannot switch to a physical resolver.
func (p Probe) TunnelLookup(ctx context.Context, x engine.Exit, host string) ([]netip.Addr, error) {
	if len(x.DNS) == 0 {
		return nil, fmt.Errorf("missing tunnel DNS")
	}
	bind, err := windows.BindControl(singbox.TunName)
	if err != nil {
		return nil, err
	}
	d := net.Dialer{Control: bind}
	addr := net.JoinHostPort(x.DNS[0].String(), strconv.Itoa(p.DNSPort))
	res := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		if len(x.Outbound) > 0 {
			network = "tcp"
		}
		return d.DialContext(ctx, network, addr)
	}}
	return res.LookupNetIP(ctx, "ip", strings.TrimSuffix(host, ".")+".")
}

// CheckProxy sends a fresh DNS transaction over the active outbound. A local
// TUN handshake or a cached answer is insufficient to show that the relay works.
func (p Probe) CheckProxy(ctx context.Context, x engine.Exit) error {
	if len(x.DNS) == 0 {
		return fmt.Errorf("missing proxy DNS")
	}
	bind, err := windows.BindControl(singbox.TunName)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout())
	defer cancel()
	d := net.Dialer{Control: bind}
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(x.DNS[0].String(), strconv.Itoa(p.DNSPort)))
	if err != nil {
		return err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	q := []byte{0, 17, 0, 0, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 2, 0, 1}
	_, _ = rand.Read(q[2:4])
	if _, err = c.Write(q); err != nil {
		return err
	}
	var size [2]byte
	if _, err = io.ReadFull(c, size[:]); err != nil {
		return err
	}
	resp := make([]byte, binary.BigEndian.Uint16(size[:]))
	if _, err = io.ReadFull(c, resp); err != nil {
		return err
	}
	if len(resp) < 12 || resp[0] != q[2] || resp[1] != q[3] || resp[2]&0x80 == 0 {
		return fmt.Errorf("invalid proxy DNS response")
	}
	return nil
}

// CheckRoutes samples Windows route selection without sending a packet.
// Check each VPN resolver independently, even when the planner merged its
// address into a larger network. WFP covers the entire network.
func (p Probe) CheckRoutes(ctx context.Context, x engine.Exit, plan policy.Plan) error {
	return p.checkRoutes(ctx, x, plan, source)
}

func (p Probe) checkRoutes(ctx context.Context, x engine.Exit, plan policy.Plan, route func(netip.Addr) (netip.Addr, error)) error {
	check := func(addr netip.Addr) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		addr = addr.Unmap()
		// Without IPv6 the policy rejects IPv6 instead of routing it.
		if addr.Is6() && !x.HasIPv6 {
			return nil
		}
		if slices.ContainsFunc(x.ServerIPs, func(server netip.Addr) bool { return server.Unmap() == addr }) {
			return nil
		}
		src, err := route(addr)
		if err != nil || !p.TunPrefix.Contains(src) && !singbox.TunPrefix6.Contains(src) {
			return fmt.Errorf("probe: protected destination outside the TUN")
		}
		return nil
	}
	for _, dns := range x.DNS {
		if err := check(dns); err != nil {
			return err
		}
	}
	must, err := plan.Mandatory(nil, x.Subnets)
	if err != nil {
		return err
	}
	for _, network := range must {
		a := network.Masked().Addr()
		if !policy.IsLocal(a) {
			continue
		}
		if network.Contains(a.Next()) {
			a = a.Next()
		}
		if err := check(a); err != nil {
			return err
		}
	}
	return nil
}
