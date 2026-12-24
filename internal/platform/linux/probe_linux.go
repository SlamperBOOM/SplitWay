//go:build linux && !android

package linux

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/sys/unix"

	"splitway/internal/engine"
	"splitway/internal/engine/singbox"
)

func usesResolved() bool {
	b, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		return false
	}
	found := false
	for line := range strings.Lines(string(b)) {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "nameserver" {
			if fields[1] != "127.0.0.53" && fields[1] != "127.0.0.54" {
				return false
			}
			found = true
		}
	}
	return found
}

// Verification reports only fixed stage names. Never surface the output of
// ip, resolvectl, or the user's resolver configuration in a diagnostic.
func waitForNetwork(parent context.Context, x engine.Exit) string {
	stage, delayed := observeStartup(parent, x, 10*time.Second)
	if !delayed || parent.Err() != nil {
		return stage
	}
	// A paused guest can miss the whole startup window. Leave protection
	// active. Only an incomplete observation may get one new window, only
	// before Ready. A conflicting rule or a negative probe is still fatal.
	switch stage {
	case "tun", "startup-timeout", "policy-read-timeout", "resolved-timeout", "route-timeout", "resolved-pending":
		log.Print("SplitWay rechecking network after delayed startup")
		stage, delayed = observeStartup(parent, x, 4*time.Second)
		// If another pause consumed the entire new window, the engine
		// may never have had a chance to bring up the TUN. This remains
		// a failed connection. Distinguish it from a running but absent TUN.
		if stage == "startup-timeout" || (delayed && (stage == "tun" || stage == "resolved-pending")) {
			return "recheck-timeout"
		}
		if !delayed && stage == "resolved-pending" {
			// The engine's one-shot DNS update may itself have timed out
			// while the guest was paused. Reading again cannot publish it.
			return "interrupted-dns"
		}
	}
	return stage
}

func observeStartup(parent context.Context, x engine.Exit, budget time.Duration) (string, bool) {
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	deadline, _ := ctx.Deadline()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	last := time.Now()
	delayed := false
	pending := false
	for {
		stage := networkIssue(ctx, x)
		if stage == "resolved-dns" {
			// A foreign routing domain or an unexpected DNS server must
			// never become a retryable timeout, even across a pause.
			return stage, false
		}
		now := time.Now()
		if now.Sub(last) >= 4*time.Second {
			delayed = true
		}
		last = now
		if stage == "" && ctx.Err() == nil && now.Before(deadline) {
			return "", delayed
		}
		if now.Before(deadline) {
			pending = stage == "resolved-pending"
			select {
			case <-ctx.Done():
			case <-ticker.C:
				if ctx.Err() == nil && time.Now().Before(deadline) {
					continue
				}
			}
		}
		if parent.Err() != nil {
			return "cancelled", delayed
		}
		if stage == "" {
			stage = "startup-timeout"
		}
		if pending && (stage == "resolved-timeout" || stage == "policy-read-timeout") {
			// The last poll can straddle the deadline. Keep the previous
			// complete observation when it was only missing tunnel DNS.
			stage = "resolved-pending"
		}
		return stage, delayed || time.Since(last) >= 4*time.Second
	}
}

func networkIssue(ctx context.Context, x engine.Exit) string {
	tun, err := net.InterfaceByName(singbox.TunName)
	if err != nil || tun.Flags&net.FlagUp == 0 {
		return "tun"
	}
	if !usesResolved() {
		return "stub-resolver"
	}
	for _, family := range []string{"-4", "-6"} {
		out, err := inspect(ctx, "/usr/sbin/ip", "-N", family, "rule", "show")
		if err != nil {
			if ctx.Err() != nil {
				return "policy-read-timeout"
			}
			return "policy-read"
		}
		if !compatibleRules(out, true) {
			return "policy-rules"
		}
	}
	domains, err := inspect(ctx, "/usr/bin/resolvectl", "domain")
	// A scheduling pause may interrupt the *next* read. Do not lose an
	// observed competing route by converting it to a DNS query timeout.
	if resolvedStage(tun.Index, domains, "") == "resolved-dns" {
		return "resolved-dns"
	}
	if err != nil {
		if ctx.Err() != nil {
			return "resolved-timeout"
		}
		return "resolved-domains"
	}
	dns, err := inspect(ctx, "/usr/bin/resolvectl", "dns")
	stage := resolvedStage(tun.Index, domains, dns)
	if stage == "resolved-dns" {
		return stage
	}
	if err != nil && ctx.Err() != nil {
		return "resolved-timeout"
	}
	if err != nil {
		return "resolved-dns"
	}
	if stage != "" {
		return stage
	}
	ok := routesOK(x, func(dst netip.Addr) netip.Addr {
		d := net.Dialer{}
		c, err := d.DialContext(ctx, "udp", netip.AddrPortFrom(dst, 443).String())
		if err != nil {
			return netip.Addr{}
		}
		defer c.Close()
		return c.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap()
	})
	if !ok {
		if ctx.Err() != nil {
			return "route-timeout"
		}
		return "route-probe"
	}
	return ""
}

// Compile routes the exit's resolver via the relay before DNS hijacking.
// Pin the socket too: even if the TUN disappears, a fresh NS query must
// never fall back to a physical connection or system resolver cache.
func tunnelDialer() net.Dialer {
	return net.Dialer{Control: func(_, _ string, raw syscall.RawConn) error {
		var bindErr error
		if err := raw.Control(func(fd uintptr) {
			bindErr = unix.BindToDevice(int(fd), singbox.TunName)
		}); err != nil {
			return err
		}
		return bindErr
	}}
}

func probeRelay(ctx context.Context, dns netip.Addr) bool {
	d := tunnelDialer()
	c, err := d.DialContext(ctx, "tcp", netip.AddrPortFrom(dns, 53).String())
	if err != nil {
		return false
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()

	var nonce [2]byte
	_, _ = rand.Read(nonce[:])
	query := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: binary.BigEndian.Uint16(nonce[:]), RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("."), Type: dnsmessage.TypeNS, Class: dnsmessage.ClassINET}},
	}
	body, err := query.Pack()
	lengthBytes := len(body)
	if err != nil || lengthBytes > 65535 {
		return false
	}
	if _, err := c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(lengthBytes)), body...)); err != nil {
		return false
	}
	var length [2]byte
	if _, err := io.ReadFull(c, length[:]); err != nil {
		return false
	}
	answer := make([]byte, binary.BigEndian.Uint16(length[:]))
	if _, err := io.ReadFull(c, answer); err != nil {
		return false
	}
	var msg dnsmessage.Message
	return msg.Unpack(answer) == nil && msg.ID == query.ID && msg.Response && msg.RCode == dnsmessage.RCodeSuccess &&
		len(msg.Questions) == 1 && msg.Questions[0] == query.Questions[0] && len(msg.Answers) > 0
}
