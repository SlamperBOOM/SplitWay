package policy

import (
	"errors"
	"sync"

	"customvpnclient/internal/rules"
	"customvpnclient/internal/store"
)

// ErrNotFound means no policy or rule list has the requested ID.
var ErrNotFound = errors.New("not found")

const (
	policiesDoc, rulelistsDoc = "policies", "rulelists"
	docVersion                = 1
)

// Repo persists policies and rule lists.
// shortcut: only what profile import needs (EnsureDefault, Get); policy.* and rules.list.*
// operations arrive with T069.
type Repo struct {
	Store *store.Store
	mu    sync.Mutex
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
