package linux

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"splitway/internal/engine"
	"splitway/internal/engine/singbox"
	"splitway/internal/policy"
	"splitway/internal/rules"
)

var errVerification = errors.New("VERIFY_FAILED: cannot confirm the tunnel, DNS or routing policy")

// ErrRouteCleanup takes precedence over a requested disconnect or reload.
// The service must not release an armed firewall on an unverified teardown.
var ErrRouteCleanup = errors.New("VERIFY_FAILED: cannot confirm removal of tunnel policy rules")

// startupRead is for read-only preflight and snapshots before Ready. A long
// scheduling pause can outlast an entire observation. Repeat it once from
// scratch, only after a missed deadline, never on a definitive rejection.
func startupRead(parent context.Context, budget time.Duration, read func(context.Context) error) error {
	for attempt := 0; ; attempt++ {
		if err := parent.Err(); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(parent, budget)
		deadline, _ := ctx.Deadline()
		err := read(ctx)
		cancel()
		if parent.Err() != nil {
			return parent.Err()
		}
		if err != nil && !errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		late := time.Since(deadline)
		if late < 0 {
			return err
		}
		if attempt != 0 || late < Handshake {
			return context.DeadlineExceeded
		}
	}
}

// The relay must be excluded from the TUN. The probe resolver must always
// traverse the relay. Reject contradictory policy instead of overriding it.
func validExit(x engine.Exit, plan policy.Plan, server string) bool {
	if len(x.ServerIPs) == 0 || len(x.DNS) == 0 || !plan.Mode.Valid() {
		return false
	}
	if plan.Mode == rules.Whitelist {
		host := strings.ToLower(strings.TrimSuffix(server, "."))
		if slices.Contains(plan.Domains, host) || slices.ContainsFunc(plan.Suffixes, func(suffix string) bool {
			return strings.HasSuffix(host, suffix)
		}) {
			return false
		}
	}
	for _, addr := range x.ServerIPs {
		addr = addr.Unmap()
		if !addr.IsGlobalUnicast() || slices.Contains(x.DNS, addr) || singbox.TunPrefix.Contains(addr) || singbox.TunPrefix6.Contains(addr) {
			return false
		}
		for _, prefix := range plan.Prefixes {
			if plan.Mode == rules.Whitelist && prefix.Contains(addr) ||
				plan.Mode == rules.Blacklist && slices.ContainsFunc(x.DNS, prefix.Contains) {
				return false
			}
		}
	}
	return true
}

// sing-tun deletes all rules in its reserved priority range even on startup.
// Check both families before launching it. ip -N prints table IDs numerically.
// An earlier rule may take precedence for a specific address even when
// both default-route probes follow the TUN. Check again during the session.
func compatibleRules(ruleList string, active bool) bool {
	for line := range strings.Lines(ruleList) {
		raw, body, ok := strings.Cut(line, ":")
		priority, err := strconv.Atoi(strings.TrimSpace(raw))
		if !ok || err != nil {
			return false
		}
		lookup := strings.Join(strings.Fields(body), " ")
		if priority == 0 && (lookup == "from all lookup local" || lookup == "from all lookup 255") {
			continue
		}
		if active && priority == 8999 && lookup == "from all oif "+exitName+" lookup "+exitTable {
			continue
		}
		if priority < 9000 || (!active && priority <= 9010) {
			return false
		}
	}
	return true
}

func routingSpaceFree(ruleList, routeList string, native bool) bool {
	if native {
		// During an interrupted start the native tunnel remains open.
		// Remove exactly its one rule and one route from the *snapshot*.
		// Duplicates, detached bindings and any other use of its table
		// must still fail the ordinary preflight below.
		var ok bool
		ruleList, ok = withoutBinding(ruleList, exitPriority+": from all oif "+exitName+" lookup "+exitTable, false)
		if !ok {
			return false
		}
		routeList, ok = withoutBinding(routeList, "default dev "+exitName+" table "+exitTable, true)
		if !ok {
			return false
		}
	}
	if !compatibleRules(ruleList, false) {
		return false
	}
	for _, list := range []string{ruleList, routeList} {
		fields := strings.Fields(list)
		for i, word := range fields {
			if i > 0 && (word == "2022" || word == exitTable) && (fields[i-1] == "lookup" || fields[i-1] == "table") {
				return false
			}
		}
	}
	return true
}

func withoutBinding(list, match string, route bool) (string, bool) {
	var rest strings.Builder
	found := false
	for line := range strings.Lines(list) {
		flat := strings.Join(strings.Fields(line), " ")
		if !found && (flat == match || (route && strings.HasPrefix(flat, match+" "))) {
			found = true
			continue
		}
		rest.WriteString(line)
	}
	return rest.String(), found
}

// systemd-resolved publishes the tunnel, its routing domain and its DNS
// servers asynchronously. Only startup may wait for an incomplete snapshot.
// Unexpected values or competing domain routes always fail verification.
func resolvedStage(index int, domains, servers string) string {
	link := "Link " + strconv.Itoa(index) + " (" + singbox.TunName + ")"
	var root, ready, domainSeen, serverSeen bool
	for line := range strings.Lines(domains) {
		name, domain, ok := strings.Cut(line, ":")
		if !ok {
			return "resolved-dns"
		}
		if name == link {
			if domainSeen {
				return "resolved-dns"
			}
			domainSeen = true
		}
		if domain = strings.TrimSpace(domain); domain != "" {
			if name != link || domain != "~." {
				return "resolved-dns"
			}
			root = true
		}
	}
	for line := range strings.Lines(servers) {
		name, dns, ok := strings.Cut(line, ":")
		if !ok {
			return "resolved-dns"
		}
		if name == link {
			addrs := strings.Fields(dns)
			if serverSeen || slices.ContainsFunc(addrs, func(s string) bool {
				return s != "198.18.0.2" && s != "fdfe:dcba:9876::2"
			}) {
				return "resolved-dns"
			}
			serverSeen = true
			ready = len(addrs) > 0
		}
	}
	if !root || !ready {
		return "resolved-pending"
	}
	return ""
}

// These source selections send no packets. Even when the exit cannot carry
// IPv6, the TUN must catch it so the engine's reject rule actually runs.
func routesOK(x engine.Exit, source func(netip.Addr) netip.Addr) bool {
	for _, a := range x.DNS {
		if !singbox.TunPrefix.Contains(source(a)) && !singbox.TunPrefix6.Contains(source(a)) {
			return false
		}
	}
	for _, dst := range []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("2001:db8::1")} {
		for slices.Contains(x.ServerIPs, dst) {
			dst = dst.Next()
		}
		src := source(dst)
		if dst.Is4() && !singbox.TunPrefix.Contains(src) || dst.Is6() && !singbox.TunPrefix6.Contains(src) {
			return false
		}
	}
	// The adapter can resolve multiple relay addresses, including addresses
	// unreachable on this network. Only a working physical path counts.
	havePath := false
	for _, server := range x.ServerIPs {
		src := source(server)
		if singbox.TunPrefix.Contains(src) || singbox.TunPrefix6.Contains(src) {
			return false
		}
		havePath = havePath || src.IsValid()
	}
	return havePath
}

// Recheck after each tick, and check cancellation and process exit again
// after a probe. A reply received while the engine died cannot mark it ready.
func monitorEngine(ctx context.Context, done <-chan struct{}, ticks <-chan time.Time, check func(context.Context) bool, ready func()) error {
	for {
		ok := check(ctx)
		if ctx.Err() != nil {
			return nil
		}
		select {
		case <-done:
			return errVerification
		default:
		}
		if !ok {
			return errVerification
		}
		if ready != nil {
			ready()
			ready = nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-done:
			if ctx.Err() != nil {
				return nil
			}
			return errVerification
		case <-ticks:
		}
	}
}

// Reserved priorities were empty at preflight. Compare both the selectors
// and order before removing any rule. A foreign rule, a changed table or a
// still attached interface means the state no longer belongs to this run.
func sessionRules(rules string) string {
	var selected strings.Builder
	for line := range strings.Lines(rules) {
		pref, body, ok := strings.Cut(line, ":")
		n, err := strconv.Atoi(strings.TrimSpace(pref))
		if !ok || err != nil || n < 9000 || n > 9010 {
			continue
		}
		selected.WriteString("rule del priority " + strconv.Itoa(n) + " " + strings.Join(strings.Fields(body), " ") + "\n")
	}
	return selected.String()
}

func orphanCleanup(before, after string) string {
	attached := sessionRules(before)
	orphan := sessionRules(after)
	const marker = "iif " + singbox.TunName + " [detached] goto 9010"
	if !strings.Contains(orphan, marker) || !strings.Contains(attached, "lookup 2022") || strings.Contains(attached, "[detached]") {
		return ""
	}
	if attached != strings.Replace(orphan, marker, "iif "+singbox.TunName+" goto 9010", 1) {
		return ""
	}
	return attached
}
