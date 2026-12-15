package windows_test

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"splitway/internal/platform/windows"
	"splitway/internal/platform/windows/fake"
	"splitway/internal/store"
)

func TestStartupRecovery(t *testing.T) {
	st := store.New(t.TempDir())
	before := windows.DNSSnapshot{Interfaces: []windows.InterfaceDNS{
		{Name: "Ethernet", Servers: []netip.Addr{netip.MustParseAddr("192.168.1.1")}},
		{Name: "Wi-Fi", FromDHCP: true},
	}}
	if err := windows.SaveSnapshot(st, before); err != nil {
		t.Fatal(err)
	}

	filters := &fake.Filters{Current: []windows.Filter{{Name: "stale block", Action: windows.Block}}}
	adapters := &fake.Adapters{Stale: []string{"CustomVPN TUN", "cvpn-ovpn"}}
	dns := &fake.DNS{State: windows.DNSSnapshot{Interfaces: []windows.InterfaceDNS{{Name: "Ethernet", Servers: []netip.Addr{netip.MustParseAddr("172.19.0.2")}}}}}

	dir := t.TempDir()
	path := filepath.Join(dir, "sing-box.json")
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	latency := filepath.Join(dir, "latency-123.json")
	if err := os.WriteFile(latency, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	r := windows.Recovery{WorkDir: dir, Filters: filters, Adapters: adapters, DNS: dns, Store: st}
	if err := r.Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("stale config left behind")
	}
	if _, err := os.Stat(latency); !os.IsNotExist(err) {
		t.Fatal("stale latency config left behind")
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
	if snap, err := windows.LoadSnapshot(st); err != nil || snap != nil {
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

// Keep this independent of SaveSnapshot so a change to both ends of the
// current format cannot hide an unreadable snapshot from an older service.
func TestRecoveryReadsVersionOne(t *testing.T) {
	st := store.New(t.TempDir())
	const snapshot = `{"schemaVersion":1,"data":{"interfaces":[
		{"name":"Ethernet","servers":["192.0.2.1"],"fromDhcp":false},
		{"name":"Wi-Fi","fromDhcp":true}
	]}}`
	path := filepath.Join(st.Dir, "netsnapshot.json")
	if err := os.WriteFile(path, []byte(snapshot), 0o600); err != nil {
		t.Fatal(err)
	}
	dns := &fake.DNS{}
	r := windows.Recovery{Store: st, Filters: &fake.Filters{}, Adapters: &fake.Adapters{}, DNS: dns}
	if err := r.Run(); err != nil {
		t.Fatal(err)
	}
	got := dns.State.Interfaces
	if dns.Restored() != 1 || len(got) != 2 || got[0].Name != "Ethernet" || got[0].FromDHCP ||
		len(got[0].Servers) != 1 || got[0].Servers[0] != netip.MustParseAddr("192.0.2.1") ||
		got[1].Name != "Wi-Fi" || !got[1].FromDHCP {
		t.Fatalf("unexpected restored DNS state: %+v", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected snapshot removal, got %v", err)
	}
}
