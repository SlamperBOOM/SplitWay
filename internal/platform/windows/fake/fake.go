// Package fake provides in-memory platform managers so session and planner logic is tested
// without administrator rights (Constitution IV).
package fake

import (
	"sync"

	"customvpnclient/internal/platform/windows"
)

// Filters is an in-memory FilterManager.
type Filters struct {
	mu       sync.Mutex
	Current  []windows.Filter
	ApplyErr error // returned by the next Apply calls when set
	Applies  int
	Removes  int
}

// Apply replaces the current filters.
func (f *Filters) Apply(fs []windows.Filter) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Applies++
	if f.ApplyErr != nil {
		return f.ApplyErr
	}
	f.Current = append([]windows.Filter(nil), fs...)
	return nil
}

// RemoveAll clears the filters.
func (f *Filters) RemoveAll() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Current = nil
	f.Removes++
	return nil
}

// List returns a copy of the current filters.
func (f *Filters) List() []windows.Filter {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]windows.Filter(nil), f.Current...)
}

// Installed reports whether filters are present.
func (f *Filters) Installed() (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.Current) > 0, nil
}

// Adapters is an in-memory AdapterManager holding stale adapter names.
type Adapters struct {
	mu    sync.Mutex
	Stale []string
}

// RemoveStale removes and returns the stale adapters.
func (a *Adapters) RemoveStale() ([]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r := a.Stale
	a.Stale = nil
	return r, nil
}

// Routes is an in-memory RouteManager: alias -> ipv6 flag.
type Routes struct {
	mu     sync.Mutex
	Active map[string]bool
	AddErr error
}

// AddExitRoute records the route.
func (r *Routes) AddExitRoute(alias string, ipv6 bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.AddErr != nil {
		return r.AddErr
	}
	if r.Active == nil {
		r.Active = map[string]bool{}
	}
	r.Active[alias] = ipv6
	return nil
}

// RemoveExitRoute forgets the route.
func (r *Routes) RemoveExitRoute(alias string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.Active, alias)
	return nil
}

// Count returns how many exit routes are active.
func (r *Routes) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.Active)
}

// DNS is an in-memory DNSManager.
type DNS struct {
	mu       sync.Mutex
	State    windows.DNSSnapshot
	Restores []windows.DNSSnapshot // every restored snapshot, in order
}

// Snapshot returns the current state.
func (d *DNS) Snapshot() (windows.DNSSnapshot, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.State, nil
}

// Restore sets the state.
func (d *DNS) Restore(s windows.DNSSnapshot) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.State = s
	d.Restores = append(d.Restores, s)
	return nil
}

// Restored returns how many times Restore was called.
func (d *DNS) Restored() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.Restores)
}

// NetWatcher is a NetWatcher whose events tests send with Send.
type NetWatcher struct {
	ch   chan windows.NetEvent
	once sync.Once
}

// NewNetWatcher returns a fake watcher.
func NewNetWatcher() *NetWatcher { return &NetWatcher{ch: make(chan windows.NetEvent, 16)} }

// Send delivers an event.
func (w *NetWatcher) Send(e windows.NetEvent) { w.ch <- e }

// Events returns the event channel.
func (w *NetWatcher) Events() <-chan windows.NetEvent { return w.ch }

// Close closes the channel.
func (w *NetWatcher) Close() error {
	w.once.Do(func() { close(w.ch) })
	return nil
}

var (
	_ windows.FilterManager  = (*Filters)(nil)
	_ windows.AdapterManager = (*Adapters)(nil)
	_ windows.RouteManager   = (*Routes)(nil)
	_ windows.DNSManager     = (*DNS)(nil)
	_ windows.NetWatcher     = (*NetWatcher)(nil)
)
