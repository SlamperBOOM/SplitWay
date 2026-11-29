package policy

import (
	"context"
	"net/netip"
	"slices"
	"sync"
	"time"

	"customvpnclient/internal/rules"
)

// Resolver keeps the addresses of exact domain rules current (FR-013a) and hands out immutable
// snapshots for the evaluator and the plan. Wildcard rules cannot be enumerated: the data plane
// learns their addresses from the DNS answers passing through it (sing-box reverse mapping plus
// domain_suffix rules), so they are never looked up here.
type Resolver struct {
	// Lookup resolves through the local resolver. In production it is the system resolver:
	// before connect that is the physical network's DNS, while connected the data plane's DNS
	// split sends bypass-class names there too (FR-014).
	Lookup func(ctx context.Context, host string) ([]netip.Addr, error)
	// TTL is how long an answer is trusted. shortcut: one fixed TTL because the system resolver
	// hides record TTLs; read real TTLs if a DNS client library is ever added.
	TTL time.Duration
	Now func() time.Time

	mu      sync.Mutex
	entries map[string]resEntry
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
	now, ttl := time.Now(), r.TTL
	if r.Now != nil {
		now = r.Now()
	}
	if ttl == 0 {
		ttl = 5 * time.Minute
	}
	r.mu.Lock()
	if r.entries == nil {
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
	changed := false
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
			answers[i], errs[i] = r.Lookup(ctx, d)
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
