//go:build (linux && !android) || darwin

package main

import (
	"errors"
	"fmt"
	"net/netip"

	"splitway/internal/engine/singbox"
	"splitway/internal/platform/linux"
	"splitway/internal/policy"
	"splitway/internal/profile"
	"splitway/internal/rules"
)

func (l *library) ListPolicies() ([]policy.Policy, error) {
	return l.policies.ListPolicies()
}

func (l *library) GetPolicy(id string) (policy.Policy, error) {
	return l.policies.Get(id)
}

func (l *library) CreatePolicy(name string, mode rules.Mode) (policy.Policy, error) {
	return l.policies.SavePolicy(policy.Policy{Name: name, Mode: mode})
}

func (l *library) SavePolicy(p policy.Policy) (policy.Policy, error) {
	current, err := l.policies.Get(p.ID)
	if err != nil {
		return policy.Policy{}, err
	}
	if _, err := l.validatedRules(p.Mode, current.ListID); err != nil {
		return policy.Policy{}, err
	}
	return l.policies.SavePolicy(p)
}

func (l *library) DeletePolicy(id string) error {
	return l.policies.DeletePolicy(id)
}

func (l *library) inUse(id string) ([]string, error) {
	ps, err := l.ListProfiles()
	var names []string
	for _, p := range ps {
		if p.PolicyID == id {
			names = append(names, p.Name)
		}
	}
	return names, err
}

func (l *library) SetProfilePolicy(id, policyID string) (Profile, error) {
	if _, _, err := l.routes(policyID); err != nil {
		return Profile{}, err
	}
	return l.modify(id, profile.Update{PolicyID: &policyID})
}

func (l *library) GetRuleList(id string) (rules.List, error) {
	return l.policies.GetList(id)
}

// A preview has no policy ID. Mode-specific exclusions are checked on save.
func (l *library) NormalizeRule(r rules.Rule) (*rules.Rule, error) {
	if r.Kind == rules.App {
		path, err := executable(r.Value)
		if err != nil {
			return nil, nil
		}
		r.Value = path
	}
	if _, err := linux.Plan(rules.Whitelist, []rules.Rule{r}); err != nil || r.Source != "" {
		return nil, nil
	}
	n, err := rules.Normalize(r)
	return &n, err
}

func (l *library) SaveRuleList(list rules.List) (rules.List, error) {
	ps, err := l.ListPolicies()
	if err != nil {
		return rules.List{}, err
	}
	for _, p := range ps {
		if p.ListID != list.ID {
			continue
		}
		if err := checkExecutables(list.Rules); err != nil {
			return rules.List{}, err
		}
		if _, err := linux.Plan(p.Mode, list.Rules); err != nil {
			return rules.List{}, err
		}
		saved, err := l.policies.SaveList(list)
		if errors.Is(err, policy.ErrListChanged) {
			return rules.List{}, fmt.Errorf("RULE_LIST_CHANGED: %w", err)
		}
		return saved, err
	}
	return rules.List{}, policy.ErrNotFound
}

func (l *library) validatedRules(mode rules.Mode, listID string) ([]rules.Rule, error) {
	list, err := l.GetRuleList(listID)
	if err != nil {
		return nil, err
	}
	if err := checkExecutables(list.Rules); err != nil {
		return nil, err
	}
	if _, err := linux.Plan(mode, list.Rules); err != nil {
		return nil, err
	}
	return rules.NormalizeAll(list.Rules)
}

func (l *library) routes(policyID string) (policy.Policy, []rules.Rule, error) {
	if policyID == "" {
		return policy.None, nil, nil
	}
	p, err := l.GetPolicy(policyID)
	if err != nil {
		return policy.Policy{}, nil, err
	}
	if err := p.Validate(); err != nil {
		return policy.Policy{}, nil, err
	}
	rs, err := l.validatedRules(p.Mode, p.ListID)
	return p, rs, err
}

// Preview the configured rules locally. No DNS requests are sent for text
// entered into the checker, even with no tunnel established.
func (l *library) Explain(profileID string, kind rules.Kind, value string) (policy.Explanation, error) {
	ps, i, err := l.lookup(profileID)
	if err != nil {
		return policy.Explanation{}, err
	}
	p, rs, err := l.routes(ps[i].PolicyID)
	if err != nil {
		return policy.Explanation{}, err
	}
	if kind == rules.App {
		path, err := executable(value)
		if err != nil {
			return policy.Explanation{}, err
		}
		e := policy.Explain(p, rs, rules.Target{App: path}, nil)
		e.Target = path
		return e, nil
	}
	if kind != rules.Domain && kind != rules.IP {
		return policy.Explanation{}, errors.New("RULE_INVALID: Expected a domain or IP address")
	}
	host := rules.HostOf(value)
	var target rules.Target
	if ip, err := netip.ParseAddr(host); err == nil {
		target.IP = ip.Unmap()
		if (target.IP.Is6() && ps[i].Protocol.IsProxy()) || singbox.TunPrefix6.Contains(target.IP) || singbox.TunPrefix.Contains(target.IP) || target.IP.Zone() != "" {
			return policy.Explanation{}, errors.New("RULE_INVALID: Unsupported address")
		}
		host = target.IP.String()
		if target.IP == singbox.ProxyDNS {
			return policy.Explanation{Target: host, Action: rules.Tunnel}, nil
		}
	} else {
		n, err := rules.Normalize(rules.Rule{Kind: kind, Value: host})
		if err != nil {
			return policy.Explanation{}, errors.New("RULE_INVALID: Expected a domain or IP address")
		}
		host, target.Domain = n.Value, n.Value
	}
	e := policy.Explain(p, rs, target, nil)
	e.Target = host
	return e, nil
}
