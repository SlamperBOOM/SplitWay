package awg

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	win "golang.org/x/sys/windows"

	"customvpnclient/internal/engine"
	"customvpnclient/internal/platform/windows"
	"customvpnclient/internal/profile"
)

// TunnelName is the tunnel service name and adapter alias amneziawg-windows creates from
// <TunnelName>.conf.
const TunnelName = "cvpn-awg"

// Adapter runs an AmneziaWG tunnel through amneziawg-windows as an Interface exit (spike S-1).
type Adapter struct {
	Bin     string // pinned amneziawg.exe
	WorkDir string // service-owned, SYSTEM/Administrators-only

	// Overridable for tests.
	Verify       func(path string) error
	Resolve      func(ctx context.Context, host string) ([]netip.Addr, error)
	Run          func(ctx context.Context, bin string, args ...string) error
	Stats        func(alias string) (rx, tx uint64, err error)
	PollInterval time.Duration
	StallAfter   time.Duration // sent traffic with nothing received this long means the server is gone

	mu       sync.Mutex
	conf     string
	exit     engine.Exit
	running  bool
	stopMon  chan struct{}
	stopping atomic.Bool
	events   chan engine.Event
}

// New returns an adapter for the pinned binary.
func New(bin, workDir string, lock engine.Lock) *Adapter {
	return &Adapter{
		Bin: bin, WorkDir: workDir, Verify: lock.VerifyBinary,
		Resolve: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		},
		Run:          run,
		Stats:        windows.AdapterStats,
		PollInterval: time.Second,
		StallAfter:   90 * time.Second, // WireGuard gives up a handshake after 90 s (REKEY_ATTEMPT_TIME)
		events:       make(chan engine.Event, 256),
	}
}

func (a *Adapter) confPath() string { return filepath.Join(a.WorkDir, TunnelName+".conf") }

// Prepare validates the stored profile, builds the config, and resolves the endpoint.
func (a *Adapter) Prepare(ctx context.Context, p profile.Profile, secrets engine.Secrets) (engine.Exit, error) {
	var s profile.AWGSettings
	if err := json.Unmarshal(p.Settings, &s); err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "amneziawg: bad stored settings")
	}
	conf, err := BuildConf(s, secrets)
	if err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, err.Error())
	}
	if err := a.Verify(a.Bin); err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, err.Error())
	}
	ips, err := a.Resolve(ctx, s.Peer.Endpoint.Host)
	if err != nil || len(ips) == 0 {
		return engine.Exit{}, engine.Errorf(engine.ServerUnreachable, "cannot resolve "+s.Peer.Endpoint.Host)
	}
	x := engine.Exit{Interface: TunnelName, ServerIPs: ips, DNS: s.DNS}
	for _, p := range s.Address {
		x.HasIPv6 = x.HasIPv6 || p.Addr().Is6()
	}
	if len(x.DNS) == 0 {
		// shortcut: profile has no resolver; use a public one through the tunnel. Replace with
		// a per-profile DNS override setting if users hit this.
		x.DNS = []netip.Addr{netip.MustParseAddr("1.1.1.1")}
	}
	a.mu.Lock()
	a.conf, a.exit = conf, x
	a.mu.Unlock()
	return x, nil
}

// Start installs the tunnel service and returns once its adapter exists. Whether the server
// answers is proven by the session's probe (a DNS query through the tunnel): handshake and
// keepalive packets never show on the tunnel adapter's counters, and awg.exe cannot report
// handshakes (lab run 2026-11-27, spike S-1). WireGuard has no explicit auth failure either.
func (a *Adapter) Start(ctx context.Context) (engine.Exit, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.running {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "already started")
	}
	a.stopping.Store(false)
	if err := a.Verify(a.Bin); err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, err.Error())
	}
	if err := os.WriteFile(a.confPath(), []byte(a.conf), 0o600); err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "write config: "+err.Error())
	}
	if err := a.Run(ctx, a.Bin, "/installtunnelservice", a.confPath()); err != nil {
		a.uninstall()
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "install tunnel: "+err.Error())
	}
	t := time.NewTicker(a.PollInterval / 4)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			a.uninstall()
			return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "tunnel adapter did not appear before deadline")
		case <-t.C:
			if _, _, err := a.Stats(TunnelName); err == nil {
				a.running = true
				a.stopMon = make(chan struct{})
				a.emit(engine.Event{Kind: engine.StateChanged, Up: true})
				go a.monitor(a.stopMon)
				return a.exit, nil
			}
		}
	}
}

// monitor reports traffic and declares the exit down when the adapter vanishes or the server
// goes silent: the tunnel keeps sending but receives nothing for StallAfter.
// shortcut: inner adapter counters, not handshake age (amneziawg exposes no usable UAPI, spike
// S-1); an idle tunnel is not checked, and a one-way UDP flow for StallAfter would reconnect.
func (a *Adapter) monitor(stop <-chan struct{}) {
	t := time.NewTicker(a.PollInterval)
	defer t.Stop()
	var lastRx, txAtRx uint64
	rxAt := time.Now()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		rx, tx, err := a.Stats(TunnelName)
		if err != nil {
			a.down("tunnel adapter disappeared")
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

// Stop removes the tunnel service and its config; idempotent.
func (a *Adapter) Stop(context.Context) error {
	a.stopping.Store(true)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopMon != nil {
		close(a.stopMon)
		a.stopMon = nil
	}
	a.running = false
	a.uninstall()
	return nil
}

func (a *Adapter) uninstall() {
	ctx, cancel := context.WithTimeout(context.Background(), engine.StopTimeout)
	defer cancel()
	_ = a.Run(ctx, a.Bin, "/uninstalltunnelservice", TunnelName)
	_ = os.Remove(a.confPath()) // holds the private key
	// The service removes its adapter after the command returns; a reconnect started before that
	// takes the dying adapter for its own and loses it (lab 2026-11-29, mode switch on AWG).
	for ctx.Err() == nil {
		if _, _, err := a.Stats(TunnelName); err != nil {
			return
		}
		time.Sleep(a.PollInterval / 4)
	}
}

// Events returns the event stream.
func (a *Adapter) Events() <-chan engine.Event { return a.events }

func (a *Adapter) emit(e engine.Event) {
	select {
	case a.events <- e:
	default:
	}
}

func run(ctx context.Context, bin string, args ...string) error {
	cmd := exec.CommandContext(ctx, bin, args...) // #nosec G204 -- pinned, hash-verified binary
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: win.CREATE_NO_WINDOW}
	return cmd.Run()
}
