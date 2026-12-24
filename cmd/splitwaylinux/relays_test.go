//go:build (linux && !android) || darwin

package main

import (
	"context"
	"errors"
	"net/netip"
	"sync/atomic"
	"testing"
)

func TestProtectedRelayResolution(t *testing.T) {
	v := testDesktop(t)
	profile, err := v.ImportProfile(testVLESS, "target")
	if err != nil {
		t.Fatal(err)
	}
	var physical atomic.Int32
	v.relayLookup = func(context.Context, string, string) ([]netip.Addr, error) {
		physical.Add(1)
		return []netip.Addr{netip.MustParseAddr("192.0.2.1")}, nil
	}
	v.lookupConnected = func(context.Context, string) ([]netip.Addr, error) {
		return nil, errors.New("tunnel unavailable")
	}
	if _, ok := v.bootstrap(t.Context(), profile.ID, true); ok || physical.Load() != 0 {
		t.Fatal("protected switch used an unresolved host or fell back to the physical resolver")
	}
	ip := netip.MustParseAddr("192.0.2.2")
	v.lookupConnected = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.IPv4Unspecified(), ip}, nil
	}
	got, ok := v.bootstrap(t.Context(), profile.ID, true)
	if !ok || len(got["vpn.example"]) != 1 || got["vpn.example"][0] != ip || physical.Load() != 0 {
		t.Fatal("switch did not use only the tunnel answer")
	}
	if _, ok := v.bootstrap(t.Context(), profile.ID, false); !ok || physical.Load() != 1 {
		t.Fatal("initial address lookup failed")
	}
	t.Run("locked", func(t *testing.T) {
		v.lib.vault.(*memoryVault).locked = true
		if _, ok := v.bootstrap(t.Context(), profile.ID, true); ok || physical.Load() != 1 {
			t.Fatal("protected switch allowed a target it could not read")
		}
	})
}
