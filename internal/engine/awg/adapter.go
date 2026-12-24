//go:build windows

package awg

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/netip"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"splitway/internal/engine"
	"splitway/internal/engine/sidecar"
	"splitway/internal/platform/windows"
	"splitway/internal/profile"
)

// TunnelName is the alias of the Wintun adapter the in-process device creates.
const TunnelName = "Splitway-AmneziaWG"

// Adapter runs AmneziaWG inside the service on amneziawg-go as an Interface exit (feature 002,
// research R1). The socket to the server belongs to the service process, so the WFP permit
// names vpnsvc.exe (cmd/vpnsvc/wiring.go).
type Adapter struct {
	Wintun string // pinned wintun.dll next to vpnsvc.exe
	// WorkDir is kept for the engine contract; this adapter writes no files.
	WorkDir string

	// Overridable for tests.
	Verify       func(path string) error
	Resolve      func(ctx context.Context, host string) ([]netip.Addr, error)
	NewTunnel    func() tunnel
	Gone         func(alias string) bool // the adapter alias no longer exists
	AdapterUp    func(alias string) bool // the adapter exists and is operational
	PollInterval time.Duration
	StallAfter   time.Duration            // sent traffic with nothing received this long means the server is gone
	LinkMTU      func(dst netip.Addr) int // MTU of the link to the server, 0 unknown (003 US7)
	Log          *slog.Logger

	mu       sync.Mutex
	uapi     string
	mtu      int
	addrs    []netip.Prefix
	exit     engine.Exit
	tun      tunnel
	stopMon  chan struct{}
	monDone  chan struct{}
	stopping atomic.Bool
	events   chan engine.Event
}

// New returns an adapter using the pinned wintun.dll.
func New(wintun string, lock engine.Lock) *Adapter {
	return &Adapter{
		Wintun: wintun, Verify: lock.VerifyBinary,
		Resolve: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		},
		NewTunnel: func() tunnel { return &awgTunnel{} },
		Gone: func(alias string) bool {
			_, _, err := windows.AdapterStats(alias)
			return err != nil
		},
		AdapterUp:    windows.AdapterUp,
		LinkMTU:      windows.LinkMTU,
		Log:          slog.Default(),
		PollInterval: time.Second,
		StallAfter:   90 * time.Second, // WireGuard gives up a handshake after 90 s (REKEY_ATTEMPT_TIME)
		events:       make(chan engine.Event, 256),
	}
}

// Prepare validates the stored profile, resolves the endpoint and builds the device config.
func (a *Adapter) Prepare(ctx context.Context, p profile.Profile, secrets engine.Secrets) (engine.Exit, error) {
	var s profile.AWGSettings
	if err := json.Unmarshal(p.Settings, &s); err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "amneziawg: bad stored settings")
	}
	if err := a.Verify(a.Wintun); err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, err.Error())
	}
	ips, err := a.Resolve(ctx, s.Peer.Endpoint.Host)
	if err != nil || len(ips) == 0 {
		return engine.Exit{}, engine.Errorf(engine.ServerUnreachable, "cannot resolve "+s.Peer.Endpoint.Host)
	}
	ep := ips[0].Unmap()
	for _, ip := range ips { // IPv4 first: a dual-stack name must not pin the tunnel to IPv6
		if ip.Unmap().Is4() {
			ep = ip.Unmap()
			break
		}
	}
	uapi, err := BuildUAPI(s, secrets, netip.AddrPortFrom(ep, s.Peer.Endpoint.Port))
	if err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, err.Error())
	}
	x := engine.Exit{Interface: TunnelName, ServerIPs: ips, DNS: s.DNS, HasIPv6: hasIPv6(s)}
	for _, pr := range s.Address {
		x.Subnets = append(x.Subnets, pr.Masked()) // 004 FR-007: the tunnel's subnet stays in the tunnel
	}
	if len(x.DNS) == 0 {
		// shortcut: profile has no resolver; use a public one through the tunnel. Replace with
		// a per-profile DNS override setting if users hit this.
		x.DNS = []netip.Addr{netip.MustParseAddr("1.1.1.1")}
	}
	mtu := s.MTU
	if mtu == 0 {
		link := a.LinkMTU(ep)
		mtu = TunnelMTU(link, ep.Is6())
		a.Log.Info("amneziawg mtu from the link", "linkMtu", link, "mtu", mtu)
	}
	a.mu.Lock()
	a.uapi, a.mtu, a.addrs, a.exit = uapi, mtu, s.Address, x
	a.mu.Unlock()
	return x, nil
}

// Start creates the device and returns once its adapter is up. Whether the server answers is
// proven by the session's probe (a DNS query through the tunnel); WireGuard has no explicit
// auth failure.
func (a *Adapter) Start(ctx context.Context) (engine.Exit, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tun != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "already started")
	}
	a.stopping.Store(false)
	if err := a.Verify(a.Wintun); err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, err.Error())
	}
	t := a.NewTunnel()
	if err := t.Up(ctx, TunnelName, a.mtu, a.uapi, a.addrs); err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "amneziawg: "+err.Error())
	}
	slog.Info("amneziawg engine started", "engine", "amneziawg-go "+moduleVersion()) // FR-012
	a.tun = t
	a.stopMon, a.monDone = make(chan struct{}), make(chan struct{})
	a.emit(engine.Event{Kind: engine.StateChanged, Up: true})
	go a.monitor(t, a.stopMon, a.monDone)
	return a.exit, nil
}

// monitor reports traffic and declares the exit down when the device fails or the server goes
// silent: the tunnel keeps sending but receives nothing for StallAfter. The device counters
// include handshakes and keepalives, so an idle tunnel with PersistentKeepalive stays alive.
func (a *Adapter) monitor(t tunnel, stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	tick := time.NewTicker(a.PollInterval)
	defer tick.Stop()
	var lastRx, txAtRx uint64
	rxAt, wasUp := time.Now(), false
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
		}
		rx, tx, err := t.Stats()
		if err != nil {
			a.down("tunnel device stopped")
			return
		}
		// A disabled or removed adapter leaves the device running but cut off. Only after it was
		// seen up once: right after creation Windows may still report it as not ready.
		if up := a.AdapterUp(TunnelName); up {
			wasUp = true
		} else if wasUp {
			a.down("tunnel adapter down")
			return
		}
		a.emit(engine.Event{Kind: engine.Traffic, BytesDown: rx, BytesUp: tx})
		switch {
		case rx != lastRx:
			lastRx, txAtRx, rxAt = rx, tx, time.Now()
		case tx > txAtRx && time.Since(rxAt) > a.StallAfter:
			a.down("server not responding")
			return
		}
	}
}

func (a *Adapter) down(reason string) {
	if !a.stopping.Load() {
		a.emit(engine.Event{Kind: engine.StateChanged, Up: false, Reason: reason})
	}
}

// Stop closes the device and waits for its adapter to vanish; idempotent.
func (a *Adapter) Stop(context.Context) error {
	a.stopping.Store(true)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopMon != nil {
		close(a.stopMon)
		<-a.monDone // the monitor must not read a closed device
		a.stopMon = nil
	}
	if a.tun == nil {
		return nil
	}
	_ = a.tun.Close()
	a.tun = nil
	// A reconnect started before Windows drops the alias would take the dying adapter for its
	// own (lab 2026-11-29, 001); Wintun removes it on close, so this is normally immediate.
	ctx, cancel := context.WithTimeout(context.Background(), sidecar.StopTimeout)
	defer cancel()
	for ctx.Err() == nil && !a.Gone(TunnelName) {
		time.Sleep(a.PollInterval / 4)
	}
	return nil
}

// Events returns the event stream.
func (a *Adapter) Events() <-chan engine.Event { return a.events }

func (a *Adapter) emit(e engine.Event) {
	select {
	case a.events <- e:
	default:
	}
}

func moduleVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, d := range bi.Deps {
			if d.Path == "github.com/amnezia-vpn/amneziawg-go/v3" {
				return d.Version
			}
		}
	}
	return "unknown"
}
