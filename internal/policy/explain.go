package policy

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"splitway/internal/rules"
)

// Explanation is the rules.explain result (FR-013).
type Explanation struct {
	Target          string       `json:"target,omitempty"` // what was checked after normalization, e.g. the host of a pasted link
	Action          rules.Action `json:"action"`
	MatchedRule     *rules.Rule  `json:"matchedRule,omitempty"`
	ResolvedIPs     []netip.Addr `json:"resolvedIPs,omitempty"`
	SharedIPWarning string       `json:"sharedIPWarning,omitempty"`
}

// Explain says what the data plane does with target under p and its active list's rules. res
// holds the resolved addresses of the listed domains and of the target domain. Domain rules work
// by address, so a domain sharing an address with another known domain gets a warning: a rule for
// either one also catches the other (spec Assumptions). Pure.
func Explain(p Policy, list []rules.Rule, t rules.Target, res rules.Resolutions) Explanation {
	t.Domain = strings.ToLower(strings.TrimSuffix(t.Domain, "."))
	m := rules.Match(list, p.Mode, t, res)
	if isLocalTarget(t, res) && (p.Mode != rules.Whitelist || m.Rule == nil) {
		m = rules.Result{Action: rules.Bypass} // 004 FR-006, FR-008: only a whitelist pulls a local address in
	}
	e := Explanation{Action: m.Action, MatchedRule: m.Rule}
	if t.Domain == "" {
		return e
	}
	e.ResolvedIPs = res[t.Domain]
	if p.Mode != rules.Blacklist && p.Mode != rules.Whitelist {
		return e // no rules apply, so a shared address changes nothing
	}
	var shared []string
	for d, as := range res {
		if d != t.Domain && slices.ContainsFunc(as, func(a netip.Addr) bool { return slices.Contains(e.ResolvedIPs, a) }) {
			shared = append(shared, d)
		}
	}
	if len(shared) > 0 {
		slices.Sort(shared)
		e.SharedIPWarning = fmt.Sprintf("%s shares an address with %s: a rule for one of them also applies to the others.",
			t.Domain, strings.Join(shared, ", "))
	}
	return e
}

// isLocalTarget reports whether every address the target uses is local; an app alone is not.
func isLocalTarget(t rules.Target, res rules.Resolutions) bool {
	if t.IP.IsValid() {
		return IsLocal(t.IP)
	}
	as := res[t.Domain]
	return t.Domain != "" && len(as) > 0 && !slices.ContainsFunc(as, func(a netip.Addr) bool { return !IsLocal(a) })
}

// Explainer answers rules.explain for a profile.
type Explainer struct {
	// PolicyOf returns the profile's policy; None for no policy or a missing one (004 FR-012).
	PolicyOf func(profileID string) (Policy, bool, error)
	Lists    func(id string) (rules.List, error)
	Resolver *Resolver // the session's resolver: read through Snapshot and Lookup only
}

// explainLookupTimeout bounds the lookups one explain may do.
const explainLookupTimeout = 3 * time.Second

// Explain resolves what the session's snapshot lacks (the target, listed domains not yet
// resolved) on a private resolver, so the running session's entries never change.
func (x *Explainer) Explain(ctx context.Context, profileID string, t rules.Target) (Explanation, error) {
	pol, _, err := x.PolicyOf(profileID)
	if err != nil {
		return Explanation{}, err
	}
	var list []rules.Rule
	if id := pol.ActiveListID(); id != "" {
		l, err := x.Lists(id)
		if err != nil {
			return Explanation{}, err
		}
		list = l.Rules
	}
	res := x.Resolver.Snapshot()
	var missing []rules.Rule
	if t.Domain != "" {
		missing = append(missing, rules.Rule{Kind: rules.Domain, Value: t.Domain})
	}
	for _, r := range list {
		if r.Kind == rules.Domain && res[r.Value] == nil {
			missing = append(missing, r)
		}
	}
	if len(missing) > 0 {
		ctx, cancel := context.WithTimeout(ctx, explainLookupTimeout)
		defer cancel()
		own := &Resolver{Lookup: x.Resolver.Lookup}
		own.Refresh(ctx, missing)
		for d, as := range own.Snapshot() {
			res[d] = as
		}
	}
	return Explain(pol, list, t, res), nil
}
