package rules

import (
	"net/netip"
	"strings"
)

// Action is the routing decision for a flow.
type Action string

// Actions.
const (
	Tunnel Action = "tunnel"
	Bypass Action = "bypass"
)

// Resolutions is an immutable snapshot of resolved addresses keyed by normalized domain or
// wildcard rule value ("example.com", "*.example.com"). The resolver builds it; Match never
// mutates it.
type Resolutions map[string][]netip.Addr

// Target is what is being routed: any of the application, the destination IP, and the
// destination domain may be set.
type Target struct {
	App    string
	IP     netip.Addr
	Domain string
}

// Result is the evaluator output. Rule is the winning rule, nil if none matched.
type Result struct {
	Action Action
	Rule   *Rule
}

// Match decides tunnel or bypass for target. It is pure: no I/O, no lookups (Constitution
// III). rules must be normalized. Precedence (FR-009): app > ip > domain > domainWildcard
// (longer suffix wins) > cidr (longer prefix wins).
func Match(rules []Rule, mode Mode, t Target, res Resolutions) Result {
	if mode != Blacklist && mode != Whitelist {
		return Result{Action: Tunnel}
	}
	listed, onMiss := Bypass, Tunnel
	if mode == Whitelist {
		listed, onMiss = Tunnel, Bypass
	}
	if r := winner(rules, t, res); r != nil {
		return Result{Action: listed, Rule: r}
	}
	return Result{Action: onMiss}
}

func winner(rules []Rule, t Target, res Resolutions) *Rule {
	domain := strings.ToLower(strings.TrimSuffix(t.Domain, "."))
	// Addresses the flow may use: the given IP, or what the target domain resolved to.
	var ips []netip.Addr
	if t.IP.IsValid() {
		ips = []netip.Addr{t.IP.Unmap()}
	} else if domain != "" {
		ips = res[domain]
	}
	hasIP := func(want []netip.Addr) bool {
		for _, a := range ips {
			for _, b := range want {
				if a == b.Unmap() {
					return true
				}
			}
		}
		return false
	}

	var best *Rule
	bestRank, bestLen := 0, -1
	consider := func(r *Rule, rank, length int) {
		if rank > bestRank || rank == bestRank && length > bestLen {
			best, bestRank, bestLen = r, rank, length
		}
	}
	for i := range rules {
		r := &rules[i]
		switch r.Kind {
		case App:
			if t.App != "" && appMatches(r.Value, t.App) {
				consider(r, 5, 0)
			}
		case IP:
			if a, err := netip.ParseAddr(r.Value); err == nil && hasIP([]netip.Addr{a}) {
				consider(r, 4, 0)
			}
		case Domain:
			if domain == r.Value || hasIP(res[r.Value]) {
				consider(r, 3, len(r.Value))
			}
		case DomainWildcard:
			suffix := r.Value[1:] // ".example.com"
			if strings.HasSuffix(domain, suffix) && len(domain) > len(suffix) || hasIP(res[r.Value]) {
				consider(r, 2, len(suffix))
			}
		case CIDR:
			if p, err := netip.ParsePrefix(r.Value); err == nil {
				for _, a := range ips {
					if p.Contains(a) {
						consider(r, 1, p.Bits())
						break
					}
				}
			}
		}
	}
	return best
}

// AppScope returns the folder of an app rule and whether the rule covers every executable in
// that folder and its subfolders (FR-008a as amended 2026-11-11). Rules for executables in a
// drive or share root, directly in a top-level folder, or under the Windows folder cover only
// that executable, so one rule never captures a shared folder.
func AppScope(path string) (folder string, wholeFolder bool) {
	i := strings.LastIndex(path, `\`)
	if i < 0 {
		return "", false
	}
	folder = path[:i]
	var rest string
	switch {
	case strings.HasPrefix(folder, `\\`): // \\server\share\...
		parts := strings.SplitN(folder[2:], `\`, 3)
		if len(parts) < 3 {
			return folder, false
		}
		rest = parts[2]
	case len(folder) == 2 && folder[1] == ':': // drive root
		return folder + `\`, false
	default:
		rest = folder[3:]
	}
	segs := strings.Split(rest, `\`)
	if len(segs) < 2 || strings.EqualFold(segs[0], "Windows") {
		return folder, false
	}
	return folder, true
}

func appMatches(rule, app string) bool {
	if IsUnixApp(rule) {
		return rule == app
	}
	if strings.EqualFold(rule, app) {
		return true
	}
	folder, whole := AppScope(rule)
	prefix := folder + `\`
	return whole && len(app) > len(prefix) && strings.EqualFold(app[:len(prefix)], prefix)
}
