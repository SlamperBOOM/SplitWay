package ipc

import (
	"context"
	"encoding/json"
	"errors"

	"splitway/internal/policy"
	"splitway/internal/rules"
)

// CodeRuleListChanged signals a stale list snapshot. Reload before editing again.
const CodeRuleListChanged = "RULE_LIST_CHANGED"

// PolicyService is what the policy.* and rules.list.* handlers need (policy.Repo in production).
type PolicyService interface {
	ListPolicies() ([]policy.Policy, error)
	Get(id string) (policy.Policy, error)
	SavePolicy(p policy.Policy) (policy.Policy, error)
	DeletePolicy(id string) error
	GetList(id string) (rules.List, error)
	SaveList(l rules.List) (rules.List, error)
}

// PolicyImportParams carries a portable policy document as an embedded JSON value.
type PolicyImportParams struct {
	Document json.RawMessage `json:"document"`
}

// PolicySaveParams are the params of policy.save (004 plan, IPC changes): an empty ID creates the
// policy together with its empty rule list; the result carries the list's ID. A listId in the
// request is ignored, so it is not a field. The service validates name and mode (BAD_REQUEST).
type PolicySaveParams struct {
	ID   string     `json:"id,omitempty"`
	Name string     `json:"name"`
	Mode rules.Mode `json:"mode"`
}

// RuleListParams are the params of rules.list.save. Rules are validated by the service and
// rejected with RULE_INVALID, so this type has no Validate of its own.
type RuleListParams rules.List

// RegisterPolicy registers policy and rule-list methods. changed notifies a connected
// session after edits to existing state (FR-011).
func RegisterPolicy(r *Router, svc interface {
	PolicyService
	ExportShare(id string) (policy.ShareExport, error)
	ImportShare(data []byte) (policy.Policy, error)
}, changed func()) {
	registerRules(r, svc, changed)
	Register(r, "policy.export", func(_ context.Context, p IDParams) (policy.ShareExport, error) {
		out, err := svc.ExportShare(p.ID)
		// The compact document is at most 4 MiB, below the 8 MiB IPC frame limit.
		return out, policyErr(err)
	})
	Register(r, "policy.import", func(_ context.Context, p PolicyImportParams) (policy.Policy, error) {
		out, err := svc.ImportShare(p.Document)
		return out, policyErr(err)
	})
	Register(r, "policy.list", func(context.Context, Empty) ([]policy.Policy, error) {
		ps, err := svc.ListPolicies()
		if ps == nil {
			ps = []policy.Policy{}
		}
		return ps, policyErr(err)
	})
	Register(r, "policy.get", func(_ context.Context, p IDParams) (policy.Policy, error) {
		pol, err := svc.Get(p.ID)
		return pol, policyErr(err)
	})
	Register(r, "policy.save", func(_ context.Context, p PolicySaveParams) (policy.Policy, error) {
		pol, err := svc.SavePolicy(policy.Policy{ID: p.ID, Name: p.Name, Mode: p.Mode})
		if err == nil {
			changed()
		}
		return pol, policyErr(err)
	})
	// policy.delete deletes the policy and its list; a policy in use is refused with BAD_REQUEST
	// naming the profiles (004 FR-005).
	Register(r, "policy.delete", func(_ context.Context, p IDParams) (Empty, error) {
		return Empty{}, policyErr(svc.DeletePolicy(p.ID))
	})
	Register(r, "rules.list.get", func(_ context.Context, p IDParams) (rules.List, error) {
		l, err := svc.GetList(p.ID)
		return l, policyErr(err)
	})
	Register(r, "rules.list.save", func(_ context.Context, p RuleListParams) (rules.List, error) {
		if p.Rules == nil {
			p.Rules = []rules.Rule{}
		}
		l, err := svc.SaveList(rules.List(p))
		if err == nil {
			changed()
		}
		return l, policyErr(err)
	})
}

func policyErr(err error) error {
	var inv *policy.InvalidError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &inv) && inv.Rule:
		return Errorf(CodeRuleInvalid, "%s", inv.Msg)
	case errors.As(err, &inv):
		return Errorf(CodeBadRequest, "%s", inv.Msg)
	case errors.Is(err, policy.ErrListChanged):
		return Errorf(CodeRuleListChanged, "The rules changed in another window. Review the latest list and try again.")
	case errors.Is(err, policy.ErrNotFound):
		return Errorf(CodeNotFound, "%s", "policy or rule list not found")
	}
	return err // becomes INTERNAL without details
}
