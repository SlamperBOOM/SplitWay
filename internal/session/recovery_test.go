package session

import (
	"testing"

	"customvpnclient/internal/platform/windows/fake"
	"customvpnclient/internal/store"
)

// The service dies while connected with the kill switch on: the filters outlive it (no leak in
// between, FR-018), and recovery at the next start removes them and the leftover adapters (SC-006).
func TestCrashThenRecovery(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok"}, true)
	_ = e.m.Connect("p")
	e.waitState(t, Connected)
	// Crash: the manager never tears down; only its OS state (filters, adapters) remains.
	filters := &fake.Filters{Current: e.filters.Current}
	if ok, _ := filters.Installed(); !ok {
		t.Fatal("no filters installed before the crash")
	}
	adapters := &fake.Adapters{Stale: []string{"CustomVPN TUN", "cvpn-awg"}}
	dns := &fake.DNS{}
	if err := (Recovery{Filters: filters, Adapters: adapters, DNS: dns, Store: store.New(t.TempDir())}).Run(); err != nil {
		t.Fatal(err)
	}
	if ok, _ := filters.Installed(); ok {
		t.Fatal("filters survive recovery")
	}
	if len(adapters.Stale) != 0 {
		t.Fatal("adapters survive recovery")
	}
	if dns.Restored() != 0 {
		t.Fatal("DNS restored without a snapshot")
	}
}
