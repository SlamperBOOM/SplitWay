package policy

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"

	"splitway/internal/rules"
	"splitway/internal/store"
)

// ErrNotFound means no policy or rule list has the requested ID.
var ErrNotFound = errors.New("not found")

// ErrListChanged means the list has changed since it was read.
var ErrListChanged = errors.New("rule list changed")

// InvalidError is input the data model rejects; Rule marks a bad rule or rule count.
type InvalidError struct {
	Msg  string
	Rule bool
}

func (e *InvalidError) Error() string { return e.Msg }

const (
	policiesDoc, rulelistsDoc = "policies", "rulelists"
	// docVersion 2: one list per policy (feature 004); version 1 is converted on first load.
	docVersion = 2
)

// Repo persists policies and the rule lists they own (004 FR-002).
type Repo struct {
	Store *store.Store
	// InUse returns the names of the profiles that use a policy; such a policy cannot be deleted.
	InUse func(policyID string) ([]string, error)
	Log   *slog.Logger // optional; records the one-time conversion
	mu    sync.Mutex
}

// load reads both documents, converting version-1 data once (004 FR-010). Callers hold r.mu.
func (r *Repo) load() ([]Policy, []rules.List, error) {
	var raw json.RawMessage
	v, err := r.Store.LoadVersion(policiesDoc, docVersion, &raw)
	if err != nil {
		return nil, nil, err
	}
	var ls []rules.List
	if _, err := r.Store.Load(rulelistsDoc, docVersion, &ls); err != nil {
		return nil, nil, err
	}
	if v == 1 {
		var old []policyV1
		if err := json.Unmarshal(raw, &old); err != nil {
			return nil, nil, err
		}
		ps, cls := convertV1(old, ls)
		// Lists first: a policy must never point at a list that does not exist.
		if err := r.Store.Save(rulelistsDoc, docVersion, cls); err != nil {
			return nil, nil, err
		}
		if err := r.Store.Save(policiesDoc, docVersion, ps); err != nil {
			return nil, nil, err
		}
		if r.Log != nil {
			r.Log.Info("converted policies to version 2", "before", len(old), "after", len(ps))
		}
		return ps, cls, nil
	}
	var ps []Policy
	if raw != nil {
		if err := json.Unmarshal(raw, &ps); err != nil {
			return nil, nil, err
		}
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

// SavePolicy creates (empty ID) or replaces a policy (004 plan D3). Create makes the policy's
// empty list, named after it; update keeps the stored list whatever ListID says and renames the
// list with the policy.
func (r *Repo) SavePolicy(p Policy) (Policy, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ps, ls, err := r.load()
	if err != nil {
		return Policy{}, err
	}
	i := -1
	if p.ID != "" {
		if i = slices.IndexFunc(ps, func(q Policy) bool { return q.ID == p.ID }); i < 0 {
			return Policy{}, ErrNotFound
		}
		p.ListID = ps[i].ListID
	} else {
		p.ListID = "new" // placeholder so Validate checks the rest
	}
	if err := p.Validate(); err != nil {
		return Policy{}, &InvalidError{Msg: err.Error()}
	}
	p.Name = strings.TrimSpace(p.Name)
	if i < 0 {
		return r.createPolicy(ps, ls, p, []rules.Rule{})
	}
	ps[i] = p
	if j := slices.IndexFunc(ls, func(l rules.List) bool { return l.ID == p.ListID }); j >= 0 {
		ls[j].Name = p.Name
	}
	// Lists first: a policy must never point at a list that does not exist.
	if err := r.Store.Save(rulelistsDoc, docVersion, ls); err != nil {
		return Policy{}, err
	}
	return p, r.Store.Save(policiesDoc, docVersion, ps)
}

// createPolicy publishes a fully populated policy and its list. Callers hold r.mu.
func (r *Repo) createPolicy(ps []Policy, ls []rules.List, p Policy, entries []rules.Rule) (Policy, error) {
	p.ID, p.ListID = store.NewID(), store.NewID()
	next := append(ls, rules.List{ID: p.ListID, Name: p.Name, Rules: entries})
	if err := r.Store.Save(rulelistsDoc, docVersion, next); err != nil {
		return Policy{}, err
	}
	if err := r.Store.Save(policiesDoc, docVersion, append(ps, p)); err != nil {
		if rollback := r.Store.Save(rulelistsDoc, docVersion, ls); rollback != nil {
			err = errors.Join(err, fmt.Errorf("restore rule lists: %w", rollback))
		}
		return Policy{}, err
	}
	return p, nil
}

// ImportShare creates a new, unassigned policy from a validated portable document.
func (r *Repo) ImportShare(data []byte) (Policy, error) {
	doc, err := decodeShare(data)
	if err != nil {
		return Policy{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	ps, ls, err := r.load()
	if err != nil {
		return Policy{}, err
	}
	return r.createPolicy(ps, ls, Policy{Name: doc.Name, Mode: doc.Mode}, doc.Rules)
}

// ExportShare reads the policy and its list from one repository snapshot.
func (r *Repo) ExportShare(id string) (ShareExport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ps, ls, err := r.load()
	if err != nil {
		return ShareExport{}, err
	}
	i := slices.IndexFunc(ps, func(p Policy) bool { return p.ID == id })
	if i < 0 {
		return ShareExport{}, ErrNotFound
	}
	p := ps[i]
	j := slices.IndexFunc(ls, func(l rules.List) bool { return l.ID == p.ListID })
	if j < 0 {
		return ShareExport{}, ErrNotFound
	}
	return encodeShare(p, ls[j])
}

// DeletePolicy removes a policy no profile uses, together with its list (004 FR-002, FR-005).
func (r *Repo) DeletePolicy(id string) error {
	if r.InUse != nil {
		names, err := r.InUse(id)
		if err != nil {
			return err
		}
		if len(names) > 0 {
			return &InvalidError{Msg: "the policy is used by: " + strings.Join(names, ", ")}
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
	listID := ps[i].ListID
	ps = slices.Delete(ps, i, i+1)
	ls = slices.DeleteFunc(ls, func(l rules.List) bool { return l.ID == listID })
	// Policy first: a policy must never point at a list that does not exist.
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

// SaveList normalizes and stores the rules of an existing list. Lists are created with their
// policy and keep its name, so the name in l is ignored.
func (r *Repo) SaveList(l rules.List) (rules.List, error) {
	return r.saveList(l, nil)
}

// SaveListIfUnchanged atomically checks the previous list and saves its replacement.
func (r *Repo) SaveListIfUnchanged(l, expected rules.List) (rules.List, error) {
	return r.saveList(l, &expected)
}

func (r *Repo) saveList(l rules.List, expected *rules.List) (rules.List, error) {
	if l.ID == "" {
		return rules.List{}, &InvalidError{Msg: "a rule list is created with its policy"}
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
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ls, err := r.load()
	if err != nil {
		return rules.List{}, err
	}
	i := slices.IndexFunc(ls, func(q rules.List) bool { return q.ID == l.ID })
	if i < 0 {
		return rules.List{}, ErrNotFound
	}
	if l.Version != ls[i].Version {
		return rules.List{}, ErrListChanged
	}
	if expected != nil && (ls[i].ID != expected.ID || ls[i].Name != expected.Name || !slices.Equal(ls[i].Rules, expected.Rules)) {
		return rules.List{}, ErrListChanged
	}
	l.Name = ls[i].Name
	if err := l.Validate(); err != nil { // count and duplicates
		return rules.List{}, &InvalidError{Msg: err.Error(), Rule: true}
	}
	l.Version = store.NewID()
	ls[i] = l
	return l, r.Store.Save(rulelistsDoc, docVersion, ls)
}

// Get returns a policy by ID.
func (r *Repo) Get(id string) (Policy, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ps, _, err := r.load()
	if err != nil {
		return Policy{}, err
	}
	for _, p := range ps {
		if p.ID == id {
			return p, nil
		}
	}
	return Policy{}, ErrNotFound
}

// ForProfile returns the policy a profile names (004 plan D2): None for an empty ID, and None
// with found == false for an ID that does not exist. A read error is returned, never None, so a
// broken store fails the connect (fail-closed).
func (r *Repo) ForProfile(id string) (p Policy, found bool, err error) {
	if id == "" {
		return None, true, nil
	}
	p, err = r.Get(id)
	if errors.Is(err, ErrNotFound) {
		return None, false, nil
	}
	if err != nil {
		return Policy{}, false, err
	}
	return p, true, nil
}

// Lists returns every rule list.
func (r *Repo) Lists() ([]rules.List, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ls, err := r.load()
	return ls, err
}

// EditLists saves all edits to the rule list document in one write.
func (r *Repo) EditLists(edit func([]rules.List) (bool, error)) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, lists, err := r.load()
	if err != nil {
		return err
	}
	// Keep the previous slices for comparison. Give the callback its own
	// copies so even an in-place edit invalidates that list's revision.
	before := slices.Clone(lists)
	for i := range lists {
		lists[i].Rules = slices.Clone(lists[i].Rules)
	}
	changed, err := edit(lists)
	if err != nil || !changed {
		return err
	}
	for i := range lists {
		if !slices.Equal(before[i].Rules, lists[i].Rules) {
			lists[i].Version = store.NewID()
		}
	}
	return r.Store.Save(rulelistsDoc, docVersion, lists)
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
