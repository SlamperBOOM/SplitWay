package policy

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"

	"splitway/internal/rules"
)

type fakeDNS struct {
	mu      sync.Mutex
	answers map[string][]netip.Addr
	calls   map[string]int
}

func (f *fakeDNS) lookup(_ context.Context, host string) ([]netip.Addr, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[host]++
	a, ok := f.answers[host]
	if !ok {
		return nil, errors.New("no such host")
	}
	return a, nil
}

func (f *fakeDNS) set(host string, ips ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var as []netip.Addr
	for _, s := range ips {
		as = append(as, netip.MustParseAddr(s))
	}
	f.answers[host] = as
}

func TestResolver(t *testing.T) {
	dns := &fakeDNS{answers: map[string][]netip.Addr{}, calls: map[string]int{}}
	dns.set("bank.example", "198.51.100.10", "2001:db8::10")
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	r := &Resolver{Lookup: dns.lookup, TTL: time.Minute, Now: func() time.Time { return now }}
	list := []rules.Rule{
		{Kind: rules.Domain, Value: "bank.example"},
		{Kind: rules.Domain, Value: "gone.example"}, // does not resolve
		{Kind: rules.DomainWildcard, Value: "*.bank.example"},
		{Kind: rules.IP, Value: "203.0.113.7"},
	}
	ctx := context.Background()

	if !r.Refresh(ctx, list) {
		t.Fatal("first refresh must report a change")
	}
	snap := r.Snapshot()
	if got := snap["bank.example"]; !slices.Equal(got, addrList("198.51.100.10", "2001:db8::10")) {
		t.Errorf("bank.example -> %v", got)
	}
	if _, ok := snap["*.bank.example"]; ok {
		t.Error("wildcards are learned by the data plane from DNS answers, never looked up")
	}
	if dns.calls["*.bank.example"]+dns.calls["bank.example."]+dns.calls["203.0.113.7"] != 0 {
		t.Errorf("only domain rules are looked up: %v", dns.calls)
	}

	// Before the TTL expires nothing is asked again.
	dns.set("bank.example", "198.51.100.11")
	if r.Refresh(ctx, list) || dns.calls["bank.example"] != 1 {
		t.Fatalf("refresh before expiry looked up again: %v", dns.calls)
	}
	// After expiry the new answer replaces the old one: stale addresses are dropped.
	now = now.Add(2 * time.Minute)
	if !r.Refresh(ctx, list) {
		t.Fatal("changed answer not reported")
	}
	if got := r.Snapshot()["bank.example"]; !slices.Equal(got, addrList("198.51.100.11")) {
		t.Errorf("after expiry -> %v, want only the new address", got)
	}
	// A failed lookup keeps the last good answer (it is retried on the next refresh).
	delete(dns.answers, "bank.example")
	now = now.Add(2 * time.Minute)
	r.Refresh(ctx, list)
	if got := r.Snapshot()["bank.example"]; !slices.Equal(got, addrList("198.51.100.11")) {
		t.Errorf("failed lookup dropped the last answer: %v", got)
	}
	// A domain no longer listed is forgotten.
	if !r.Refresh(ctx, list[2:]) {
		t.Fatal("removing a domain rule must report a change")
	}
	if len(r.Snapshot()) != 0 {
		t.Errorf("removed domain kept: %v", r.Snapshot())
	}
}

func TestResolverSnapshotIsImmutable(t *testing.T) {
	dns := &fakeDNS{answers: map[string][]netip.Addr{}, calls: map[string]int{}}
	dns.set("a.example", "192.0.2.1")
	r := &Resolver{Lookup: dns.lookup}
	r.Refresh(context.Background(), []rules.Rule{{Kind: rules.Domain, Value: "a.example"}})
	s := r.Snapshot()
	s["a.example"][0] = netip.MustParseAddr("192.0.2.99")
	if r.Snapshot()["a.example"][0] != netip.MustParseAddr("192.0.2.1") {
		t.Fatal("snapshot shares memory with the resolver")
	}
}

func addrList(s ...string) []netip.Addr {
	var out []netip.Addr
	for _, a := range s {
		out = append(out, netip.MustParseAddr(a))
	}
	return out
}

func TestTunnelRefreshIsolated(t *testing.T) {
	r := &Resolver{Lookup: func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("10.0.0.1")}, nil
	}}
	list := []rules.Rule{{Kind: rules.Domain, Value: "private.example"}}
	r.Refresh(context.Background(), list)
	r.RefreshTunnel(context.Background(), list, "exit", func(context.Context, string) ([]netip.Addr, error) { return nil, errors.New("timeout") })
	if len(r.Snapshot()) != 0 {
		t.Fatal("physical DNS response reused for protected name")
	}
}
