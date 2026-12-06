package policy

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"customvpnclient/internal/rules"
	"customvpnclient/internal/store"
)

// ErrNotFound means no policy or rule list has the requested ID.
var ErrNotFound = errors.New("not found")

// InvalidError is input the data model rejects; Rule marks a bad rule or rule count.
type InvalidError struct {
	Msg  string
	Rule bool
}

func (e *InvalidError) Error() string { return e.Msg }

const (
	policiesDoc, rulelistsDoc = "policies", "rulelists"
	docVersion                = 1
)

// Repo persists policies and rule lists.
type Repo struct {
	Store *store.Store
	// InUse reports whether a profile uses a policy; such a policy cannot be deleted.
	InUse func(policyID string) (bool, error)
	mu    sync.Mutex
}

func (r *Repo) load() ([]Policy, []rules.List, error) {
	var ps []Policy
	var ls []rules.List
	if _, err := r.Store.Load(policiesDoc, docVersion, &ps); err != nil {
		return nil, nil, err
	}
	if _, err := r.Store.Load(rulelistsDoc, docVersion, &ls); err != nil {
		return nil, nil, err
	}
	return ps, ls, nil
}

// ListPolicies returns every policy.
func (r *Repo) ListPolicies() ([]Policy, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ps, _, err := r.load()
	return ps, err
}

// SavePolicy creates (empty ID) or replaces a policy. Both its lists must exist; switching the
// mode keeps both lists (FR-010).
func (r *Repo) SavePolicy(p Policy) (Policy, error) {
	if err := p.Validate(); err != nil {
		return Policy{}, &InvalidError{Msg: err.Error()}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	ps, ls, err := r.load()
	if err != nil {
		return Policy{}, err
	}
	for _, id := range []string{p.BlacklistListID, p.WhitelistListID} {
		if !slices.ContainsFunc(ls, func(l rules.List) bool { return l.ID == id }) {
			return Policy{}, &InvalidError{Msg: fmt.Sprintf("rule list %s does not exist", id)}
		}
	}
	if p.ID == "" {
		p.ID = store.NewID()
		ps = append(ps, p)
	} else if i := slices.IndexFunc(ps, func(q Policy) bool { return q.ID == p.ID }); i >= 0 {
		ps[i] = p
	} else {
		return Policy{}, ErrNotFound
	}
	return p, r.Store.Save(policiesDoc, docVersion, ps)
}

// DeletePolicy removes a policy no profile uses, and its lists unless another policy uses them.
func (r *Repo) DeletePolicy(id string) error {
	if r.InUse != nil {
		used, err := r.InUse(id)
		if err != nil {
			return err
		}
		if used {
			return &InvalidError{Msg: "the policy is used by a profile"}
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	ps, ls, err := r.load()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(ps, func(q Policy) bool { return q.ID == id })
	if i < 0 {
		return ErrNotFound
	}
	ps = slices.Delete(ps, i, i+1)
	ls = slices.DeleteFunc(ls, func(l rules.List) bool {
		return !slices.ContainsFunc(ps, func(q Policy) bool { return q.BlacklistListID == l.ID || q.WhitelistListID == l.ID })
	})
	// Policy first: a policy must never point at lists that do not exist.
	if err := r.Store.Save(policiesDoc, docVersion, ps); err != nil {
		return err
	}
	return r.Store.Save(rulelistsDoc, docVersion, ls)
}

// GetList returns a rule list by ID.
func (r *Repo) GetList(id string) (rules.List, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ls, err := r.load()
	if err != nil {
		return rules.List{}, err
	}
	for _, l := range ls {
		if l.ID == id {
			return l, nil
		}
	}
	return rules.List{}, ErrNotFound
}

// SaveList normalizes and stores a rule list, creating it when the ID is empty.
func (r *Repo) SaveList(l rules.List) (rules.List, error) {
	if n := utf8.RuneCountInString(strings.TrimSpace(l.Name)); n < 1 || n > 64 {
		return rules.List{}, &InvalidError{Msg: "rule list name must be 1-64 characters"}
	}
	norm := make([]rules.Rule, len(l.Rules))
	for i, rule := range l.Rules {
		n, err := rules.Normalize(rule)
		if err != nil {
			return rules.List{}, &InvalidError{Msg: fmt.Sprintf("rule %d (%s %q): %v", i+1, rule.Kind, rule.Value, err), Rule: true}
		}
		norm[i] = n
	}
	l.Rules = norm
	if err := l.Validate(); err != nil { // count and duplicates
		return rules.List{}, &InvalidError{Msg: err.Error(), Rule: true}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ls, err := r.load()
	if err != nil {
		return rules.List{}, err
	}
	if l.ID == "" {
		l.ID = store.NewID()
		ls = append(ls, l)
	} else if i := slices.IndexFunc(ls, func(q rules.List) bool { return q.ID == l.ID }); i >= 0 {
		ls[i] = l
	} else {
		return rules.List{}, ErrNotFound
	}
	return l, r.Store.Save(rulelistsDoc, docVersion, ls)
}

// EnsureDefault returns the ID of the default policy (mode off, two empty lists), creating it
// on first use (data-model: created on first import).
func (r *Repo) EnsureDefault() (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ps []Policy
	if _, err := r.Store.Load(policiesDoc, docVersion, &ps); err != nil {
		return "", err
	}
	for _, p := range ps {
		if p.Name == "Default" {
			return p.ID, nil
		}
	}
	var lists []rules.List
	if _, err := r.Store.Load(rulelistsDoc, docVersion, &lists); err != nil {
		return "", err
	}
	bl := rules.List{ID: store.NewID(), Name: "Default blacklist", Rules: []rules.Rule{}}
	wl := rules.List{ID: store.NewID(), Name: "Default whitelist", Rules: []rules.Rule{}}
	p := New(store.NewID(), "Default", bl.ID, wl.ID)
	// Lists first: a policy must never point at lists that do not exist.
	if err := r.Store.Save(rulelistsDoc, docVersion, append(lists, bl, wl)); err != nil {
		return "", err
	}
	if err := r.Store.Save(policiesDoc, docVersion, append(ps, p)); err != nil {
		return "", err
	}
	return p.ID, nil
}

// Get returns a policy by ID.
func (r *Repo) Get(id string) (Policy, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ps []Policy
	if _, err := r.Store.Load(policiesDoc, docVersion, &ps); err != nil {
		return Policy{}, err
	}
	for _, p := range ps {
		if p.ID == id {
			return p, nil
		}
	}
	return Policy{}, ErrNotFound
}

// Lists returns every rule list.
func (r *Repo) Lists() ([]rules.List, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ls, err := r.load()
	return ls, err
}

// ReplaceAll stores ps and ls as the whole set (backup restore); the caller validated them.
// Lists first: a policy must never point at lists that do not exist.
func (r *Repo) ReplaceAll(ps []Policy, ls []rules.List) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.Store.Save(rulelistsDoc, docVersion, ls); err != nil {
		return err
	}
	return r.Store.Save(policiesDoc, docVersion, ps)
}
