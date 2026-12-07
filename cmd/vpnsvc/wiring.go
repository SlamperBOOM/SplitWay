package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	"customvpnclient/internal/engine"
	"customvpnclient/internal/engine/awg"
	"customvpnclient/internal/engine/openvpn"
	"customvpnclient/internal/engine/singbox"
	"customvpnclient/internal/ipc"
	"customvpnclient/internal/platform/windows"
	"customvpnclient/internal/profile"
	"customvpnclient/internal/session"
	"customvpnclient/internal/subscription"
)

// engines locates the pinned files, all inside the install folder (feature 002): sing-box and
// OpenVPN under engines\, the ovpn-dco driver package under engines\ovpn-dco, wintun.dll next to
// vpnsvc.exe. Every use re-hashes the file against engines.lock (contract rule 6).
type engines struct {
	lock                                     engine.Lock
	lockErr                                  error
	self                                     string // vpnsvc.exe: owns the in-process AmneziaWG socket (WFP permit)
	singBox, openVPN, tapctl, dcoInf, wintun string
}

func findEngines() engines {
	exe, _ := os.Executable()
	root := filepath.Dir(exe)
	dir := filepath.Join(root, "engines")
	e := engines{
		self:    exe,
		singBox: filepath.Join(dir, "sing-box", "sing-box.exe"),
		openVPN: filepath.Join(dir, "openvpn", "openvpn.exe"),
		tapctl:  filepath.Join(dir, "openvpn", "tapctl.exe"),
		dcoInf:  filepath.Join(dir, "ovpn-dco", "ovpn-dco.inf"),
		wintun:  filepath.Join(root, "wintun.dll"),
	}
	e.lock, e.lockErr = engine.LoadLock(filepath.Join(dir, "engines.lock"))
	return e
}

// forProfile is the only place outside the adapter packages that maps a protocol to its engine
// (Constitution II).
func (e engines) forProfile(workDir string, servers *serverLookup) func(profile.Profile) (session.Engine, error) {
	return func(p profile.Profile) (session.Engine, error) {
		if e.lockErr != nil {
			return session.Engine{}, fmt.Errorf("engines.lock: %w", e.lockErr)
		}
		switch p.Protocol {
		case profile.OpenVPN:
			a := openvpn.New(e.openVPN, e.tapctl, workDir, e.lock)
			a.Resolve = servers.lookup
			a.DriverInstalled = func() bool { return windows.DcoDriverInstalled(e.dcoInf) }
			return session.Engine{Adapter: a, Sidecar: e.openVPN}, nil
		case profile.AmneziaWG:
			a := awg.New(e.wintun, e.lock)
			a.WorkDir = workDir
			a.Resolve = servers.lookup
			return session.Engine{Adapter: a, Sidecar: e.self}, nil
		case profile.VLESS, profile.VMess, profile.Trojan, profile.Shadowsocks, profile.Hysteria2:
			// An outbound of the data plane: no process, so no sidecar of its own.
			return session.Engine{Adapter: singbox.NewProxy(servers.lookup)}, nil
		}
		return session.Engine{}, fmt.Errorf("protocol %q is not supported in this version", p.Protocol)
	}
}

// refreshSubscriptions refreshes the subscriptions the user added when their interval has
// passed (003 US11); a failed one is retried after an hour. No subscription, no request.
func refreshSubscriptions(ctx context.Context, subs *subscription.Service, publish func(string, any), log *slog.Logger) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select { // the first check a minute after start: at boot the network comes up late
		case <-ctx.Done():
			return
		case <-t.C:
		}
		for _, id := range subs.Due(time.Now()) {
			if _, err := subs.Refresh(ctx, id); err != nil {
				log.Warn("subscription refresh failed", "id", id, "err", err)
			}
			publish("subscription.updated", ipc.SubscriptionEvent{ID: id})
		}
	}
}

// serverLookup resolves VPN server names. While reconnecting, the kill switch blocks the system
// resolver (it is not a sidecar), so the last good answer is used when a fresh lookup fails.
type serverLookup struct {
	mu   sync.Mutex
	last map[string][]netip.Addr
}

func newServerLookup() *serverLookup { return &serverLookup{last: map[string][]netip.Addr{}} }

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

// legacyAWGService is the per-tunnel service amneziawg.exe created for 0.1.x connections, named
// after the adapter alias of that time.
const legacyAWGService = "AmneziaWGTunnel$cvpn-awg"

// staleExits removes what a crashed session or the previous version can leave (002
// contracts/vpnsvc-install.md): engine processes started from the client's own paths only, the
// metric-9000 exit routes on the client's adapters and on the 0.1.x OpenVPN adapter, the client's
// OpenVPN adapter (it exists only while connected, 003 US13), and the 0.1.x AmneziaWG tunnel
// service. The in-process AmneziaWG adapter vanishes with the process.
type staleExits struct {
	routes         windows.RouteManager
	e              engines
	kill           func(exe string) (int, error)
	deleteService  func(name string) (bool, error)
	deleteAdapters func() ([]string, error)
}

func newStaleExits(routes windows.RouteManager, e engines) staleExits {
	return staleExits{routes: routes, e: e, kill: windows.KillByPath, deleteService: windows.DeleteServiceIfExists,
		deleteAdapters: func() ([]string, error) {
			if e.lockErr != nil {
				return nil, e.lockErr
			}
			if err := e.lock.VerifyBinary(e.tapctl); err != nil {
				return nil, err
			}
			return deleteOwnAdapters(e.tapctl)
		}}
}

func (s staleExits) RemoveStale() ([]string, error) {
	var removed []string
	// A crashed service leaves its children running: sing-box would keep the TUN up unmanaged.
	// Never a process from another path: it could be the user's own OpenVPN (FR-003).
	for _, exe := range []string{s.e.singBox, s.e.openVPN} {
		if n, _ := s.kill(exe); n > 0 {
			removed = append(removed, filepath.Base(exe))
		}
	}
	for _, alias := range []string{openvpn.DCOAdapter, awg.TunnelName, openvpn.LegacyDCOAdapter} {
		_ = s.routes.RemoveExitRoute(alias)
		removed = append(removed, alias+" route")
	}
	// The service starts with no session, so an OpenVPN adapter left now is a crashed session's.
	deleted, err := s.deleteAdapters()
	removed = append(removed, deleted...)
	if err != nil {
		return removed, fmt.Errorf("delete the OpenVPN adapter: %w", err)
	}
	if ok, err := s.deleteService(legacyAWGService); ok {
		if err != nil {
			return removed, fmt.Errorf("remove %s: %w", legacyAWGService, err)
		}
		removed = append(removed, legacyAWGService)
	}
	return removed, nil
}
