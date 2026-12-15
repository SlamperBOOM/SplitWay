package main

import (
	"errors"
	"net/netip"
	"slices"
	"testing"

	"splitway/internal/engine/singbox"
	"splitway/internal/platform/windows"
	"splitway/internal/platform/windows/fake"
	"splitway/internal/policy"
	"splitway/internal/profile"
	"splitway/internal/session"
	"splitway/internal/store"
)

func TestNetworkProtectionForProfile(t *testing.T) {
	e := engines{self: `C:\Splitway\splitway-svc.exe`, singBox: `C:\Splitway\sing-box.exe`, openVPN: `C:\Splitway\openvpn.exe`}
	for _, tc := range []struct {
		protocol profile.Protocol
		apps     []string
	}{
		{profile.AmneziaWG, []string{e.singBox, e.self}},
		{profile.OpenVPN, []string{e.singBox, e.openVPN}},
		{profile.VLESS, []string{e.singBox}},
	} {
		t.Run(string(tc.protocol), func(t *testing.T) {
			filters := &fake.Filters{}
			eng, err := e.forProfile(t.TempDir(), newServerLookup(), filters)(profile.Profile{Protocol: tc.protocol})
			if err != nil {
				t.Fatal(err)
			}
			targets := []netip.Addr{netip.MustParseAddr("203.0.113.7"), netip.MustParseAddr("2001:db8::7")}
			for _, p := range []policy.Protection{{}, {ExitHasIPv6: true}, {ExitHasIPv6: true, Transition: true}} {
				p.ProbeTargets = targets
				if err := eng.Protect(p); err != nil {
					t.Fatal(err)
				}
				for _, target := range targets {
					v6 := target.Is6()
					protocol, echo := uint8(1), uint8(8)
					if v6 {
						protocol, echo = 58, 128
					}
					remote := netip.PrefixFrom(target, target.BitLen())
					var apps []string
					var tun, probe bool
					for _, f := range filters.List() {
						if f.Action != windows.Permit || f.IPv6 != v6 {
							continue
						}
						if f.AppPath != "" && f.Protocol == 0 {
							apps = append(apps, f.AppPath)
						}
						if f.Interface == singbox.TunName {
							tun = true
						}
						if f.Protocol == protocol && f.ICMPType == echo && f.Remote == remote {
							probe = true
						}
					}
					wantTun := !p.Transition && (!v6 || p.ExitHasIPv6)
					if !slices.Equal(apps, tc.apps) || tun != wantTun || !probe {
						t.Errorf("protection %+v IPv6=%t: apps=%v tun=%t probe=%t", p, v6, apps, tun, probe)
					}
				}
			}
		})
	}
}

func TestNetworkRouteRollback(t *testing.T) {
	cause := errors.New("route failed")
	routes := &fake.Routes{AddErr: cause}
	r := exitRoutes{routes}
	if err := r.AddExitRoute("test", false); err != cause {
		t.Fatalf("ordinary route error changed: %v", err)
	}
	routes.AddErr = errors.Join(cause, windows.ErrRouteRollback)
	if err := r.AddExitRoute("test", true); !errors.Is(err, session.ErrRouteRollback) || !errors.Is(err, cause) {
		t.Fatalf("missing rollback signal or cause: %v", err)
	}
}

func TestNetworkProtectionUpdatesLANPermits(t *testing.T) {
	filters := &fake.Filters{}
	e := engines{singBox: `C:\Splitway\sing-box.exe`}
	protect := e.protection(filters)
	private := netip.MustParsePrefix("10.44.0.0/16")
	for _, p := range []policy.Protection{
		{},
		{Mandatory: []netip.Prefix{private}, Transition: true},
		{Mandatory: []netip.Prefix{private}},
		{},
	} {
		if err := protect(p); err != nil {
			t.Fatal(err)
		}
		allowed := func(addr netip.Addr) bool {
			return slices.ContainsFunc(filters.List(), func(f windows.Filter) bool {
				return f.Action == windows.Permit && f.Protocol == 0 && f.Remote.Contains(addr)
			})
		}
		if allowed(netip.MustParseAddr("10.44.1.2")) != (len(p.Mandatory) == 0) || !allowed(netip.MustParseAddr("10.45.1.2")) {
			t.Fatalf("LAN permits do not match protection %+v", p)
		}
	}
}

// A crash leaves the platform's installed filters in place. Start recovery
// from that state without invoking the normal teardown (FR-018, SC-006).
func TestCrashThenRecovery(t *testing.T) {
	e := engines{singBox: `C:\Splitway\sing-box.exe`, self: `C:\Splitway\splitway-svc.exe`}
	live := &fake.Filters{}
	if err := e.protection(live, e.self)(policy.Protection{}); err != nil {
		t.Fatal(err)
	}
	filters := &fake.Filters{Current: live.List()}
	if ok, _ := filters.Installed(); !ok {
		t.Fatal("no filters installed before the crash")
	}
	adapters := &fake.Adapters{Stale: []string{"CustomVPN TUN", "cvpn-awg"}}
	dns := &fake.DNS{}
	if err := (windows.Recovery{Filters: filters, Adapters: adapters, DNS: dns, Store: store.New(t.TempDir())}).Run(); err != nil {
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
