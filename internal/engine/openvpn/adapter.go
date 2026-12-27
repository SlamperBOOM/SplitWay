//go:build windows

package openvpn

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	win "golang.org/x/sys/windows"

	"splitway/internal/engine"
	"splitway/internal/engine/sidecar"
	"splitway/internal/platform/windows"
	"splitway/internal/profile"
)

// Adapter runs openvpn.exe as an Interface exit (contracts/engine-adapter.md).
type Adapter struct {
	Bin     string // pinned openvpn.exe
	Tapctl  string // pinned tapctl.exe from the same OpenVPN build
	Version string // pinned OpenVPN build, for the log (FR-012)
	WorkDir string // service-owned, SYSTEM/Administrators-only directory for config, log, password

	// Overridable for tests.
	Verify        func(path string) error
	EnsureAdapter func(ctx context.Context) error // creates DCOAdapter if missing
	// DriverInstalled reports whether the ovpn-dco driver package is in the driver store; nil
	// skips the check.
	DriverInstalled func() bool
	Resolve         func(ctx context.Context, host string) ([]netip.Addr, error)
	StartProc       func(bin string, args ...string) (*sidecar.Process, error)
	PickPort        func() (int, error)
	Prefixes        func(alias string) ([]netip.Prefix, error) // the adapter's subnets once connected
	Log             *slog.Logger                               // management lines during start (they carry no secrets)

	managementOwner func(net.Conn) (int, error)
	adapterExists   func(context.Context) (bool, error)
	resetAdapter    func() error
	renameProfile   func(alias, name string) error
	runTapctl       func(ctx context.Context, bin string, args ...string) error
	adapterWait     time.Duration // bound for the adapter to appear after tapctl
	adapterPoll     time.Duration

	mu       sync.Mutex
	settings profile.OpenVPNSettings
	secrets  engine.Secrets
	exit     engine.Exit
	proc     *sidecar.Process
	conn     net.Conn
	wmu      sync.Mutex
	stopping atomic.Bool
	events   chan engine.Event
}

// New returns an adapter for the pinned binaries, verified against lock before each launch.
func New(bin, tapctl, workDir string, lock engine.Lock) *Adapter {
	a := &Adapter{
		Bin: bin, Tapctl: tapctl, WorkDir: workDir, Verify: lock.VerifyBinary,
		Resolve: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		},
		StartProc:       sidecar.StartProcess,
		PickPort:        freePort,
		managementOwner: managementOwnerPID,
		Prefixes:        windows.AdapterPrefixes,
		Log:             slog.Default(),
		events:          make(chan engine.Event, 256),
		resetAdapter:    ResetDCOAdapter,
		renameProfile:   windows.RenameNetworkProfile,
		runTapctl:       runHidden,
		adapterWait:     15 * time.Second,
		adapterPoll:     200 * time.Millisecond,
	}
	// tapctl lists only present adapters; an alias lookup can still resolve a removed one.
	a.adapterExists = func(ctx context.Context) (bool, error) {
		names, err := windows.DcoAdaptersContext(ctx, a.Tapctl)
		return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, DCOAdapter) }), err
	}
	a.EnsureAdapter = a.ensureAdapter
	for _, e := range lock.Engines {
		if e.Name == "openvpn" {
			a.Version = e.Version
		}
	}
	return a
}

// ensureAdapter creates the client's ovpn-dco adapter on first use and reuses it thereafter.
// The driver itself is installed by vpnsvc install.
func (a *Adapter) ensureAdapter(ctx context.Context) error {
	if err := a.Verify(a.Tapctl); err != nil {
		return err
	}
	exists, err := a.adapterExists(ctx)
	if err != nil || exists {
		return err
	}
	if a.DriverInstalled != nil && !a.DriverInstalled() {
		return engine.Errorf(engine.DriverMissing, "The OpenVPN driver is missing. Repair the installation in Windows Settings > Apps > Splitway.")
	}
	start := time.Now()
	if err := a.runTapctl(ctx, a.Tapctl, "create", "--hwid", "ovpn-dco", "--name", DCOAdapter); err != nil {
		return err
	}
	if err := a.waitAdapter(ctx); err != nil {
		return err
	}
	a.Log.Info("openvpn adapter created", "adapter", DCOAdapter, "ms", time.Since(start).Milliseconds())
	return nil
}

// Release clears the session state from the client's adapter while keeping the device registered.
func (a *Adapter) Release(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := a.Verify(a.Tapctl); err != nil {
		return err
	}
	exists, err := a.adapterExists(ctx)
	if err != nil || !exists {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return a.resetAdapter()
}

func (a *Adapter) waitAdapter(ctx context.Context) error {
	deadline := time.Now().Add(a.adapterWait)
	for {
		exists, err := a.adapterExists(ctx)
		if err != nil || exists {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("tapctl created %s but it is not listed after %s", DCOAdapter, a.adapterWait)
		}
		time.Sleep(a.adapterPoll)
	}
}

func runHidden(ctx context.Context, bin string, args ...string) error {
	cmd := exec.CommandContext(ctx, bin, args...) // #nosec G204 -- pinned, hash-verified binary
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: win.CREATE_NO_WINDOW}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", filepath.Base(bin), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (a *Adapter) files() (cfg, pw, log string) {
	return filepath.Join(a.WorkDir, "openvpn.conf"), filepath.Join(a.WorkDir, "openvpn.mgmt"), filepath.Join(a.WorkDir, "openvpn.log")
}

// Prepare validates the stored profile and resolves the server names.
func (a *Adapter) Prepare(ctx context.Context, p profile.Profile, secrets engine.Secrets) (engine.Exit, error) {
	var s profile.OpenVPNSettings
	if err := json.Unmarshal(p.Settings, &s); err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "openvpn: bad stored settings")
	}
	s, _, err := profile.CanonicalOpenVPN(s, secrets)
	if err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, err.Error())
	}
	if err := a.Verify(a.Bin); err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, err.Error())
	}
	x := engine.Exit{Interface: DCOAdapter}
	for _, r := range s.Remotes {
		ips, err := a.Resolve(ctx, r.Host)
		if err != nil {
			return engine.Exit{}, engine.Errorf(engine.ServerUnreachable, "cannot resolve "+r.Host)
		}
		x.ServerIPs = append(x.ServerIPs, ips...)
	}
	if len(x.ServerIPs) == 0 {
		return engine.Exit{}, engine.Errorf(engine.ServerUnreachable, "no server address")
	}
	a.mu.Lock()
	a.settings, a.secrets, a.exit = s, secrets, x
	a.mu.Unlock()
	return x, nil
}

// Start launches openvpn.exe and returns when it reports CONNECTED.
func (a *Adapter) Start(ctx context.Context) (engine.Exit, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.proc != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "already started")
	}
	a.stopping.Store(false)
	x, err := a.start(ctx)
	if err != nil {
		a.cleanup()
		return engine.Exit{}, err
	}
	return x, nil
}

func (a *Adapter) start(ctx context.Context) (engine.Exit, error) {
	cfgPath, pwPath, logPath := a.files()
	cfg, err := BuildConfig(a.settings, a.secrets)
	if err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, err.Error())
	}
	pw := randomHex(16)
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "write config: "+err.Error())
	}
	if err := os.WriteFile(pwPath, []byte(pw+"\n"), 0o600); err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "write management password: "+err.Error())
	}
	_ = os.Remove(logPath)
	if err := a.Verify(a.Bin); err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, err.Error())
	}
	if err := a.EnsureAdapter(ctx); err != nil {
		if engine.CodeOf(err) != "" {
			return engine.Exit{}, err
		}
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "adapter "+DCOAdapter+": "+err.Error())
	}
	port, err := a.PickPort()
	if err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, err.Error())
	}
	a.proc, err = a.StartProc(a.Bin, Args(cfgPath, port, pwPath, logPath)...)
	if err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, err.Error())
	}
	if a.conn, err = a.dialMgmt(ctx, port, a.proc); err != nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "management interface: "+err.Error())
	}
	// The management port opens after the config is parsed, and openvpn.exe never re-reads it (no
	// SIGHUP is ever sent), so the copy holding the private key goes now (V14, FR-019).
	_ = os.Remove(cfgPath)
	lines := readLines(a.conn)
	connected := func() (engine.Exit, error) {
		x := a.exit
		b, err := os.ReadFile(logPath) // #nosec G304 -- service-owned path
		if err == nil {
			x.DNS, x.HasIPv6 = parsePushReply(string(b))
		}
		if len(x.DNS) == 0 {
			// shortcut: no pushed resolver; use a public one through the tunnel. Replace with
			// a per-profile DNS override setting if users hit this.
			x.DNS = []netip.Addr{netip.MustParseAddr("1.1.1.1")}
		}
		if a.Prefixes != nil { // 004 FR-007: the tunnel subnet stays in the tunnel
			if ps, err := a.Prefixes(DCOAdapter); err != nil {
				a.Log.Warn("openvpn tunnel subnet unknown; only its DNS server stays in the tunnel", "err", err)
			} else {
				x.Subnets = ps
			}
		}
		a.exit = x
		a.Log.Info("openvpn engine connected", "engine", "openvpn "+a.Version) // FR-012
		a.emit(engine.Event{Kind: engine.StateChanged, Up: true})
		if a.renameProfile != nil {
			go a.nameNetworkProfile(a.proc.Done())
		}
		go a.pump(lines)
		return x, nil
	}
	// The management state stream is the primary signal; the log line is a fallback in case a
	// state notification is missed (spike S-3 used the log line alone).
	poll := time.NewTicker(500 * time.Millisecond)
	defer poll.Stop()
	cmds := &cmdQueue{send: a.send}

	for {
		select {
		case <-ctx.Done():
			return engine.Exit{}, engine.Errorf(engine.ServerUnreachable, "no connection before deadline")
		case <-poll.C:
			b, err := os.ReadFile(logPath) // #nosec G304 -- service-owned log
			if err == nil && strings.Contains(string(b), "Initialization Sequence Completed") {
				return connected()
			}
		case line, ok := <-lines:
			if !ok {
				return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "openvpn exited during start")
			}
			a.Log.Info("openvpn management", "line", line) // openvpn never echoes secrets here
			if strings.HasPrefix(line, "SUCCESS:") || strings.HasPrefix(line, "ERROR:") {
				cmds.answered()
			}
			ev := parseMgmt(line)
			switch ev.kind {
			case evPasswordPrompt:
				cmds.push(pw)
			case evPasswordOK:
				cmds.push("state on", "bytecount 1")
			case evHold:
				cmds.push("hold release")
			case evNeedAuth:
				cmds.push(fmt.Sprintf(`username "Auth" %s`, quote(a.secrets[profile.SecretUsername])),
					fmt.Sprintf(`password "Auth" %s`, quote(a.secrets[profile.SecretPassword])))
			case evAuthFailed:
				return engine.Exit{}, engine.Errorf(engine.AuthFailed, "credentials rejected by the server")
			case evFatal:
				return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "openvpn: "+ev.reason)
			case evConnected:
				return connected()
			}
		}
	}
}

// cmdQueue sends one management command at a time: openvpn 2.7.9 mishandles several commands
// arriving together (lab 2026-11-28: three lines logged as `CMD 'state on'` three times, the
// rest never ran), so each waits for the previous one's SUCCESS:/ERROR: answer.
type cmdQueue struct {
	send     func(string)
	pending  []string
	inflight bool
}

func (q *cmdQueue) push(cmds ...string) {
	q.pending = append(q.pending, cmds...)
	q.next()
}

func (q *cmdQueue) answered() {
	q.inflight = false
	q.next()
}

func (q *cmdQueue) next() {
	if q.inflight || len(q.pending) == 0 {
		return
	}
	q.send(q.pending[0])
	q.pending, q.inflight = q.pending[1:], true
}

func (a *Adapter) nameNetworkProfile(stopped <-chan struct{}) {
	// Network List Manager can identify the network after OpenVPN reports CONNECTED.
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(500 * time.Millisecond)
	defer poll.Stop()
	var err error
	for {
		select {
		case <-stopped:
			return
		case <-deadline.C:
			a.Log.Warn("could not name the OpenVPN network profile", "err", err)
			return
		case <-poll.C:
			err = a.renameProfile(DCOAdapter, DCOAdapter)
			if err == nil {
				return
			}
		}
	}
}

func (a *Adapter) pump(lines <-chan string) {
	for line := range lines {
		ev := parseMgmt(line)
		switch ev.kind {
		case evBytes:
			a.emit(engine.Event{Kind: engine.Traffic, BytesDown: ev.in, BytesUp: ev.out})
		case evDown:
			if !a.stopping.Load() {
				a.emit(engine.Event{Kind: engine.StateChanged, Up: false, Reason: "openvpn " + strings.ToLower(ev.reason)})
			}
		case evAuthFailed:
			a.emit(engine.Event{Kind: engine.ErrorEvent, Err: engine.Errorf(engine.AuthFailed, "credentials rejected by the server")})
		}
	}
	if !a.stopping.Load() {
		a.emit(engine.Event{Kind: engine.StateChanged, Up: false, Reason: "openvpn exited unexpectedly"})
	}
}

// Stop asks openvpn to exit (management SIGTERM), force-kills after 5 s, removes its files.
func (a *Adapter) Stop(context.Context) error {
	a.stopping.Store(true)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cleanup()
	return nil
}

func (a *Adapter) cleanup() {
	if a.proc != nil {
		a.proc.Stop(func() error {
			a.send("signal SIGTERM")
			return a.proc.Stdin().Close()
		})
		if a.proc.ExitErr() != nil {
			// A forced stop can skip OpenVPN's own address cleanup before the next retry.
			if err := a.Release(context.Background()); err != nil {
				a.Log.Warn("resetting the OpenVPN adapter after an abnormal exit failed", "err", err)
			}
		}
		a.proc = nil
	}
	if a.conn != nil {
		_ = a.conn.Close()
		a.conn = nil
	}
	cfg, pw, _ := a.files()
	_ = os.Remove(cfg) // holds the private key
	_ = os.Remove(pw)
}

// Events returns the event stream.
func (a *Adapter) Events() <-chan engine.Event { return a.events }

func (a *Adapter) emit(e engine.Event) {
	select {
	case a.events <- e:
	default:
	}
}

func (a *Adapter) send(cmd string) {
	a.wmu.Lock()
	defer a.wmu.Unlock()
	if a.conn != nil {
		_, _ = a.conn.Write([]byte(cmd + "\n"))
	}
}

func (a *Adapter) dialMgmt(ctx context.Context, port int, p *sidecar.Process) (net.Conn, error) {
	deadline := time.Now().Add(sidecar.StopTimeout)
	for {
		var d net.Dialer
		c, err := d.DialContext(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err == nil {
			pid, lookupErr := a.managementOwner(c)
			if lookupErr != nil || pid == 0 || pid != p.PID() {
				_ = c.Close()
				return nil, fmt.Errorf("cannot verify OpenVPN management endpoint")
			}
			select {
			case <-p.Done():
				_ = c.Close()
				return nil, fmt.Errorf("openvpn exited")
			default:
				return c, nil
			}
		}
		select {
		case <-p.Done():
			return nil, fmt.Errorf("openvpn exited")
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return nil, err
		}
	}
}

// readLines yields management lines. openvpn sends the password prompt without a newline, so
// "ENTER PASSWORD:" is emitted as soon as it is complete.
func readLines(c net.Conn) <-chan string {
	ch := make(chan string, 64)
	go func() {
		defer close(ch)
		r := bufio.NewReader(c)
		var line []byte
		for {
			b, err := r.ReadByte()
			if err != nil {
				if len(line) > 0 {
					ch <- string(line)
				}
				return
			}
			switch b {
			case '\n':
				if s := strings.TrimRight(string(line), "\r"); s != "" {
					ch <- s
				}
				line = line[:0]
			default:
				line = append(line, b)
				if string(line) == "ENTER PASSWORD:" {
					ch <- string(line)
					line = line[:0]
				}
			}
		}
	}()
	return ch
}

// quote escapes a value for the management protocol (double-quoted, backslash escapes).
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}
