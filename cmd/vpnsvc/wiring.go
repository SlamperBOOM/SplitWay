package main

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	"customvpnclient/internal/engine"
	"customvpnclient/internal/engine/awg"
	"customvpnclient/internal/engine/openvpn"
	"customvpnclient/internal/platform/windows"
	"customvpnclient/internal/profile"
	"customvpnclient/internal/session"
)

// engines locates the pinned binaries. sing-box ships next to vpnsvc.exe; OpenVPN and
// AmneziaWG are installed from their pinned MSIs into Program Files. Every launch re-hashes
// the binary against engines.lock (contract rule 6).
type engines struct {
	lock                      engine.Lock
	lockErr                   error
	singBox, openVPN, amnezia string
}

func findEngines() engines {
	exe, _ := os.Executable()
	dir := filepath.Join(filepath.Dir(exe), "engines")
	pf := os.Getenv("ProgramFiles")
	e := engines{
		singBox: filepath.Join(dir, "sing-box", "sing-box.exe"),
		openVPN: filepath.Join(pf, "OpenVPN", "bin", "openvpn.exe"),
		amnezia: filepath.Join(pf, "AmneziaWG", "amneziawg.exe"),
	}
	e.lock, e.lockErr = engine.LoadLock(filepath.Join(dir, "engines.lock"))
	return e
}

// forProfile is the only place outside the adapter packages that maps a protocol to its engine
// (Constitution II).
func (e engines) forProfile(workDir string) func(profile.Profile) (session.Engine, error) {
	servers := &serverLookup{last: map[string][]netip.Addr{}}
	return func(p profile.Profile) (session.Engine, error) {
		if e.lockErr != nil {
			return session.Engine{}, fmt.Errorf("engines.lock: %w", e.lockErr)
		}
		switch p.Protocol {
		case profile.OpenVPN:
			a := openvpn.New(e.openVPN, workDir, e.lock)
			a.Resolve = servers.lookup
			return session.Engine{Adapter: a, Sidecar: e.openVPN}, nil
		case profile.AmneziaWG:
			a := awg.New(e.amnezia, workDir, e.lock)
			a.Resolve = servers.lookup
			return session.Engine{Adapter: a, Sidecar: e.amnezia}, nil
		}
		return session.Engine{}, fmt.Errorf("protocol %q is not supported in this version", p.Protocol)
	}
}

// serverLookup resolves VPN server names. While reconnecting, the kill switch blocks the system
// resolver (it is not a sidecar), so the last good answer is used when a fresh lookup fails.
type serverLookup struct {
	mu   sync.Mutex
	last map[string][]netip.Addr
}

func (s *serverLookup) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	s.mu.Lock()
	cached := s.last[host]
	s.mu.Unlock()
	if cached != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		if cached != nil {
			return cached, nil
		}
		return nil, err
	}
	s.mu.Lock()
	s.last[host] = ips
	s.mu.Unlock()
	return ips, nil
}

// staleExits removes what a crashed session can leave: running engine processes, the AmneziaWG
// tunnel service, and the metric-9000 routes on both exit adapters (the OpenVPN DCO adapter
// persists, spike S-4).
type staleExits struct {
	routes  windows.RouteManager
	workDir string
	e       engines
}

func (s staleExits) RemoveStale() ([]string, error) {
	var removed []string
	// A crashed service leaves its children running: sing-box would keep the TUN up unmanaged.
	for _, exe := range []string{s.e.singBox, s.e.openVPN} {
		if n, _ := windows.KillByPath(exe); n > 0 {
			removed = append(removed, filepath.Base(exe))
		}
	}
	_ = s.routes.RemoveExitRoute(openvpn.DCOAdapter)
	_ = s.routes.RemoveExitRoute(awg.TunnelName)
	removed = append(removed, openvpn.DCOAdapter+" route", awg.TunnelName+" route")
	if _, err := os.Stat(s.e.amnezia); err == nil {
		// Stop on a fresh adapter only uninstalls the tunnel service and deletes its config.
		_ = awg.New(s.e.amnezia, s.workDir, s.e.lock).Stop(context.Background())
		removed = append(removed, awg.TunnelName)
	}
	return removed, nil
}
