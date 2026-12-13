package ipc

import (
	"context"
	"errors"
	"net/netip"

	"splitway/internal/policy"
	"splitway/internal/profile"
	"splitway/internal/rules"
)

// RulesImportParams are the params of rules.import (contracts/rules-text-format.md).
type RulesImportParams struct {
	// Older callers import directly against the service snapshot.
	Version *string `json:"version,omitempty"`
	ListID  string  `json:"listId"`
	Content string  `json:"content"`
	Mode    string  `json:"mode"` // "append" or "replace"
}

// Validate requires listId and a known mode.
func (p *RulesImportParams) Validate() error {
	if p.ListID == "" {
		return errors.New("listId is required")
	}
	if p.Mode != "append" && p.Mode != "replace" {
		return errors.New(`mode must be "append" or "replace"`)
	}
	return nil
}

// RulesExportParams are the params of rules.export.
type RulesExportParams struct {
	ListID string `json:"listId"`
}

// Validate requires listId.
func (p *RulesExportParams) Validate() error { return requireID(p.ListID) }

// ExportResult is the rules.export result.
type ExportResult struct {
	Content string `json:"content"`
}

func registerRules(r *Router, svc PolicyService, changed func()) {
	Register(r, "rules.import", func(_ context.Context, p RulesImportParams) (rules.ImportResult, error) {
		l, err := svc.GetList(p.ListID)
		if err != nil {
			return rules.ImportResult{}, policyErr(err)
		}
		if p.Version != nil && *p.Version != l.Version {
			return rules.ImportResult{}, policyErr(policy.ErrListChanged)
		}
		var res rules.ImportResult
		l.Rules, res = rules.ImportText(l.Rules, p.Content, p.Mode == "replace")
		if _, err := svc.SaveList(l); err != nil {
			return rules.ImportResult{}, policyErr(err)
		}
		changed()
		return res, nil
	})
	Register(r, "rules.export", func(_ context.Context, p RulesExportParams) (ExportResult, error) {
		l, err := svc.GetList(p.ListID)
		if err != nil {
			return ExportResult{}, policyErr(err)
		}
		return ExportResult{Content: rules.ExportText(l.Rules)}, nil
	})
}

// ExplainTarget is what rules.explain tests: a domain, an IP address, or an application path.
type ExplainTarget struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// RulesExplainParams are the params of rules.explain.
type RulesExplainParams struct {
	ProfileID string        `json:"profileId"`
	Target    ExplainTarget `json:"target"`
}

// Validate requires profileId and a target kind explain supports.
func (p *RulesExplainParams) Validate() error {
	if p.ProfileID == "" {
		return errors.New("profileId is required")
	}
	switch p.Target.Kind {
	case string(rules.Domain), string(rules.IP), string(rules.App):
		return nil
	}
	return errors.New(`target.kind must be "domain", "ip", or "app"`)
}

// ExplainFunc is policy.Explainer.Explain in production.
type ExplainFunc func(ctx context.Context, profileID string, t rules.Target) (policy.Explanation, error)

// RegisterExplain adds rules.explain (FR-013). The target is normalized like a rule of its kind;
// a domain may be a whole link, which is checked by its host (an address host as kind ip).
func RegisterExplain(r *Router, explain ExplainFunc) {
	Register(r, "rules.explain", func(ctx context.Context, p RulesExplainParams) (policy.Explanation, error) {
		kind, value := rules.Kind(p.Target.Kind), p.Target.Value
		if kind == rules.Domain {
			value = rules.HostOf(value)
			if _, err := netip.ParseAddr(value); err == nil {
				kind = rules.IP
			}
		}
		n, err := rules.Normalize(rules.Rule{Kind: kind, Value: value})
		if err != nil {
			return policy.Explanation{}, Errorf(CodeRuleInvalid, "%s: %v", p.Target.Kind, err)
		}
		var t rules.Target
		switch n.Kind {
		case rules.Domain:
			t.Domain = n.Value
		case rules.IP:
			t.IP = netip.MustParseAddr(n.Value) // Normalize accepted it
		case rules.App:
			t.App = n.Value
		}
		e, err := explain(ctx, p.ProfileID, t)
		switch {
		case errors.Is(err, profile.ErrNotFound):
			return e, Errorf(CodeNotFound, "profile not found")
		case err != nil:
			return e, policyErr(err)
		}
		e.Target = n.Value
		return e, nil
	})
}
