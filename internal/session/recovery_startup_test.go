package session

import (
	"net/netip"
	"testing"

	"customvpnclient/internal/platform/windows"
	"customvpnclient/internal/platform/windows/fake"
	"customvpnclient/internal/store"
)

func TestStartupRecovery(t *testing.T) {
	st := store.New(t.TempDir())
	before := windows.DNSSnapshot{Interfaces: []windows.InterfaceDNS{
		{Name: "Ethernet", Servers: []netip.Addr{netip.MustParseAddr("192.168.1.1")}},
		{Name: "Wi-Fi", FromDHCP: true},
	}}
	if err := SaveSnapshot(st, before); err != nil {
		t.Fatal(err)
	}

	filters := &fake.Filters{Current: []windows.Filter{{Name: "stale block", Action: windows.Block}}}
	adapters := &fake.Adapters{Stale: []string{"CustomVPN TUN", "OpenVPN Data Channel Offload"}}
	dns := &fake.DNS{State: windows.DNSSnapshot{Interfaces: []windows.InterfaceDNS{{Name: "Ethernet", Servers: []netip.Addr{netip.MustParseAddr("172.19.0.2")}}}}}

	r := Recovery{Filters: filters, Adapters: adapters, DNS: dns, Store: st}
	if err := r.Run(); err != nil {
		t.Fatal(err)
	}
	if ok, _ := filters.Installed(); ok {
		t.Fatal("stale filters remain")
	}
	if len(adapters.Stale) != 0 {
		t.Fatal("stale adapters remain")
	}
	if dns.Restored() != 1 || len(dns.State.Interfaces) != 2 || dns.State.Interfaces[0].Servers[0] != before.Interfaces[0].Servers[0] {
		t.Fatalf("DNS not restored: %+v", dns.State)
	}
	if snap, err := LoadSnapshot(st); err != nil || snap != nil {
		t.Fatalf("snapshot not cleared: %+v %v", snap, err)
	}

	// Second run (clean start): nothing to restore, no error.
	if err := r.Run(); err != nil {
		t.Fatal(err)
	}
	if dns.Restored() != 1 {
		t.Fatal("DNS restored without a snapshot")
	}
}
