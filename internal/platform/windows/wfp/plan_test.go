package wfp

import (
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"splitway/internal/platform/windows"
)

var sidecars = []string{`C:\Program Files\Splitway\engines\sing-box.exe`, `C:\Program Files\Splitway\engines\openvpn.exe`}

func input() Input {
	return Input{SidecarApps: sidecars, TunInterface: "CustomVPN", ExitHasIPv6: true}
}

func find(fs []windows.Filter, pred func(windows.Filter) bool) []windows.Filter {
	var out []windows.Filter
	for _, f := range fs {
		if pred(f) {
			out = append(out, f)
		}
	}
	return out
}

func permitted(fs []windows.Filter, v6 bool, pred func(windows.Filter) bool) bool {
	return len(find(fs, func(f windows.Filter) bool { return f.Action == windows.Permit && f.IPv6 == v6 && pred(f) })) > 0
}

func TestPlanPermitsAndFinalBlock(t *testing.T) {
	fs, err := Plan(input())
	if err != nil {
		t.Fatal(err)
	}
	for _, v6 := range []bool{false, true} {
		for _, app := range sidecars {
			if !permitted(fs, v6, func(f windows.Filter) bool { return f.AppPath == app && f.Remote == netip.Prefix{} }) {
				t.Errorf("v6=%v: sidecar %s not permitted", v6, app)
			}
		}
		if !permitted(fs, v6, func(f windows.Filter) bool { return f.Loopback }) {
			t.Errorf("v6=%v: loopback not permitted", v6)
		}
		if !permitted(fs, v6, func(f windows.Filter) bool { return f.Interface == "CustomVPN" }) {
			t.Errorf("v6=%v: TUN interface not permitted", v6)
		}
		blocks := find(fs, func(f windows.Filter) bool { return f.Action == windows.Block && f.IPv6 == v6 })
		if len(blocks) != 1 || blocks[0] != (windows.Filter{Name: blocks[0].Name, Action: windows.Block, IPv6: v6}) {
			t.Errorf("v6=%v: want exactly one unconditional block, got %+v", v6, blocks)
		}
	}
	// 003 US7: only the DHCP client service (svchost.exe) may use the DHCP ports.
	svchost := func(f windows.Filter) bool {
		return strings.EqualFold(f.AppPath, filepath.Join(os.Getenv("SystemRoot"), "System32", "svchost.exe"))
	}
	if !permitted(fs, false, func(f windows.Filter) bool {
		return f.Protocol == 17 && f.LocalPort == 68 && f.RemotePort == 67 && svchost(f)
	}) {
		t.Error("DHCPv4 not permitted for svchost.exe only")
	}
	if !permitted(fs, true, func(f windows.Filter) bool {
		return f.Protocol == 17 && f.LocalPort == 546 && f.RemotePort == 547 && svchost(f)
	}) {
		t.Error("DHCPv6 not permitted for svchost.exe only")
	}
	// Every permit outranks the block, so the block only catches what nothing permits.
	for _, f := range fs {
		if f.Action == windows.Permit && f.Weight <= BlockWeight {
			t.Errorf("permit %q has weight %d <= block %d", f.Name, f.Weight, BlockWeight)
		}
	}
}

func TestPlanLocalNetwork(t *testing.T) {
	in := input()
	fs, _ := Plan(in)
	for _, p := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "224.0.0.0/4", "255.255.255.255/32"} {
		pr := netip.MustParsePrefix(p)
		if !permitted(fs, false, func(f windows.Filter) bool { return f.Remote == pr && f.AppPath == "" }) {
			t.Errorf("local range %s not permitted", p)
		}
	}
	for _, p := range []string{"fe80::/10", "fc00::/7", "ff00::/8"} {
		pr := netip.MustParsePrefix(p)
		if !permitted(fs, true, func(f windows.Filter) bool { return f.Remote == pr }) {
			t.Errorf("local range %s not permitted", p)
		}
	}
	// 004 FR-006: always on, one permit per range, nothing else with a remote address.
	if got := find(fs, func(f windows.Filter) bool { return f.Remote.IsValid() }); len(got) != 9 {
		t.Errorf("%d filters with a remote address, want the 9 local ranges: %+v", len(got), got)
	}
}

func TestPlanNoIPv6Exit(t *testing.T) {
	in := input()
	in.ExitHasIPv6 = false
	fs, _ := Plan(in)
	// FR-015: without an IPv6 exit, IPv6 may not leave through the tunnel either; only sidecars,
	// loopback, DHCPv6, and the local network get through.
	if permitted(fs, true, func(f windows.Filter) bool { return f.Interface != "" }) {
		t.Error("IPv6 permitted on the TUN although the exit has no IPv6")
	}
	for _, f := range find(fs, func(f windows.Filter) bool { return f.Action == windows.Permit && f.IPv6 }) {
		local := f.Remote.IsValid() && !f.Remote.Addr().Is4()
		dhcp := f.LocalPort == 546
		if f.AppPath == "" && !f.Loopback && !local && !dhcp {
			t.Errorf("unexpected IPv6 permit for non-sidecar traffic: %+v", f)
		}
	}
	if !permitted(fs, false, func(f windows.Filter) bool { return f.Interface == "CustomVPN" }) {
		t.Error("IPv4 TUN permit missing")
	}
}

func TestPlanValidation(t *testing.T) {
	for name, in := range map[string]Input{
		"no sidecars":       {TunInterface: "x"},
		"relative sidecar":  {SidecarApps: []string{"sing-box.exe"}, TunInterface: "x"},
		"no tun":            {SidecarApps: sidecars},
		"duplicate sidecar": {SidecarApps: []string{sidecars[0], sidecars[0]}, TunInterface: "x"},
	} {
		if _, err := Plan(in); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestPlanDeterministic(t *testing.T) {
	a, _ := Plan(input())
	b, _ := Plan(input())
	if !reflect.DeepEqual(a, b) {
		t.Fatal("same input, different plan")
	}
	names := map[string]bool{}
	for _, f := range a {
		if f.Name == "" || names[f.Name] {
			t.Fatalf("filter names must be unique and set: %q", f.Name)
		}
		names[f.Name] = true
	}
}

// FR-017: while the kill switch is on, only ICMP echo requests to the profiles' server
// addresses get through, besides what was permitted before.
func TestPlanProbeTargets(t *testing.T) {
	base, _ := Plan(input())
	in := input()
	in.ProbeTargets = []netip.Addr{netip.MustParseAddr("203.0.113.7"), netip.MustParseAddr("2001:db8::7")}
	fs, err := Plan(in)
	if err != nil {
		t.Fatal(err)
	}
	probes := find(fs, func(f windows.Filter) bool { return f.ICMPType != 0 })
	want := []windows.Filter{
		{Action: windows.Permit, Remote: netip.MustParsePrefix("203.0.113.7/32"), Protocol: 1, ICMPType: 8, Weight: PermitWeight},
		{Action: windows.Permit, IPv6: true, Remote: netip.MustParsePrefix("2001:db8::7/128"), Protocol: 58, ICMPType: 128, Weight: PermitWeight},
	}
	if len(probes) != len(want) {
		t.Fatalf("probe permits %+v, want %d", probes, len(want))
	}
	for i, w := range want {
		w.Name = probes[i].Name
		if probes[i] != w {
			t.Errorf("probe permit %d = %+v, want %+v", i, probes[i], w)
		}
	}
	rest := find(fs, func(f windows.Filter) bool { return f.ICMPType == 0 })
	if !reflect.DeepEqual(rest, base) {
		t.Error("probe targets changed other filters")
	}

	in.ProbeTargets = nil
	fs, _ = Plan(in)
	if !reflect.DeepEqual(fs, base) {
		t.Error("no probe targets, but the plan changed")
	}
}

func TestLANExcludesMandatory(t *testing.T) {
	in := input()
	in.Mandatory = []netip.Prefix{netip.MustParsePrefix("10.8.0.0/16"), netip.MustParsePrefix("fd00::2/128")}
	fs, err := Plan(in)
	if err != nil {
		t.Fatal(err)
	}
	for ip, want := range map[string]bool{"10.8.1.2": false, "fd00::2": false, "10.9.0.1": true, "fd00::3": true} {
		a := netip.MustParseAddr(ip)
		if permitted(fs, a.Is6(), func(f windows.Filter) bool { return f.Remote.Contains(a) }) != want {
			t.Error(ip)
		}
	}
}
