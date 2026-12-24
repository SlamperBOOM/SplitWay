package linux

import (
	"errors"

	"splitway/internal/engine/singbox"
	"splitway/internal/policy"
	"splitway/internal/rules"
)

var errRules = errors.New("RULE_INVALID: Check for duplicate, unsupported or conflicting rules")

// Plan validates before calling BuildPlan, which assumes canonical input and
// treats unknown modes as off. Never silently widen a requested bypass.
func Plan(mode rules.Mode, entries []rules.Rule) (policy.Plan, error) {
	if !mode.Valid() || len(entries) > rules.MaxListRules || (mode == rules.Off && len(entries) > 0) {
		return policy.Plan{}, errRules
	}
	normalized, err := rules.NormalizeAll(entries)
	if err != nil || len(normalized) != len(entries) {
		return policy.Plan{}, errRules
	}
	p := policy.BuildPlan(policy.Policy{Mode: mode}, normalized, nil)
	for _, app := range p.Apps {
		if !AppAvailable(app) {
			return policy.Plan{}, ErrApp
		}
	}
	for _, prefix := range p.Prefixes {
		// The same policy may serve dual-stack and IPv4-only exits. The
		// engine rejects IPv6 first when that exit has no IPv6 route.
		if prefix.Overlaps(singbox.TunPrefix6) || prefix.Overlaps(singbox.TunPrefix) || (mode == rules.Blacklist && prefix.Contains(singbox.ProxyDNS)) {
			return policy.Plan{}, errRules
		}
	}
	return p, nil
}
