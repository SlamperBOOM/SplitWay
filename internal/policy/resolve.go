package policy

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"sync"
	"time"

	"splitway/internal/rules"
)

// Resolver keeps the addresses of exact domain rules current (FR-013a) and hands out immutable
// snapshots for the evaluator and the plan. Wildcard rules cannot be enumerated: the data plane
// learns their addresses from the DNS answers passing through it (sing-box reverse mapping plus
// domain_suffix rules), so they are never looked up here.
type Resolver struct {
	// Lookup is used for bypass names only.
	Lookup func(ctx context.Context, host string) ([]netip.Addr, error)
	// TTL is how long an answer is trusted. shortcut: one fixed TTL because the system resolver
	// hides record TTLs; read real TTLs if a DNS client library is ever added.
	TTL time.Duration
	Now func() time.Time

	refreshMu sync.Mutex
	scope     string
	mu        sync.Mutex
	entries   map[string]resEntry
}

type resEntry struct {
	addrs   []netip.Addr
	expires time.Time
}

const lookupWorkers = 16

// Refresh looks up every domain rule that is new or expired, forgets domains no longer listed,
// and reports whether the snapshot changed. A failed lookup keeps the last answer and is retried
// on the next call.
func (r *Resolver) Refresh(ctx context.Context, list []rules.Rule) bool {
	return r.refresh(ctx, list, "", r.Lookup)
}

// RefreshTunnel never falls back to Lookup, even if the exit cannot resolve a name.
func (r *Resolver) RefreshTunnel(ctx context.Context, list []rules.Rule, exit string, lookup func(context.Context, string) ([]netip.Addr, error)) bool {
	return r.refresh(ctx, list, "vpn:"+exit, lookup)
}

func (r *Resolver) refresh(ctx context.Context, list []rules.Rule, scope string, lookup func(context.Context, string) ([]netip.Addr, error)) bool {
	r.refreshMu.Lock()
	defer r.refreshMu.Unlock()
	now, ttl := time.Now(), r.TTL
	if r.Now != nil {
		now = r.Now()
	}
	if ttl == 0 {
		ttl = 5 * time.Minute
	}
	r.mu.Lock()
	changed := r.scope != scope && len(r.entries) > 0
	if r.entries == nil || r.scope != scope {
		r.scope = scope
		r.entries = map[string]resEntry{}
	}
	listed := map[string]bool{}
	var due []string
	for _, rule := range list {
		if rule.Kind != rules.Domain || listed[rule.Value] {
			continue
		}
		listed[rule.Value] = true
		if e, ok := r.entries[rule.Value]; !ok || !now.Before(e.expires) {
			due = append(due, rule.Value)
		}
	}
	for d := range r.entries {
		if !listed[d] {
			delete(r.entries, d)
			changed = true
		}
	}
	r.mu.Unlock()

	answers := make([][]netip.Addr, len(due))
	errs := make([]error, len(due))
	sem := make(chan struct{}, lookupWorkers)
	var wg sync.WaitGroup
	for i, d := range due {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			if lookup == nil {
				errs[i] = errors.New("no DNS transport")
				return
			}
			answers[i], errs[i] = lookup(ctx, d)
		}()
	}
	wg.Wait()

	r.mu.Lock()
	defer r.mu.Unlock()
	for i, d := range due {
		old, had := r.entries[d]
		if errs[i] != nil {
			if !had {
				r.entries[d] = resEntry{} // expired at once: retried next time
			}
			continue
		}
		addrs := normalizeAddrs(answers[i])
		if !slices.Equal(addrs, old.addrs) {
			changed = true
		}
		r.entries[d] = resEntry{addrs: addrs, expires: now.Add(ttl)}
	}
	return changed
}

// Snapshot returns a copy of the current resolutions; later refreshes never change it.
func (r *Resolver) Snapshot() rules.Resolutions {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snapshot()
}

func (r *Resolver) snapshot() rules.Resolutions {
	out := make(rules.Resolutions, len(r.entries))
	for d, e := range r.entries {
		if len(e.addrs) > 0 {
			out[d] = slices.Clone(e.addrs)
		}
	}
	return out
}

func normalizeAddrs(as []netip.Addr) []netip.Addr {
	out := make([]netip.Addr, 0, len(as))
	for _, a := range as {
		out = append(out, a.Unmap())
	}
	slices.SortFunc(out, netip.Addr.Compare)
	return slices.Compact(out)
}

// SnapshotFor prevents answers crossing a policy or exit boundary.
func (r *Resolver) SnapshotFor(tunnel bool, exit string) rules.Resolutions {
	scope := ""
	if tunnel {
		scope = "vpn:" + exit
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if scope != r.scope {
		return nil
	}
	return r.snapshot()
}
