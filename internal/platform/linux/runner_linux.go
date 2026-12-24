//go:build linux && !android

package linux

import (
	"bytes"
	"context"
	"errors"
	"golang.org/x/sys/unix"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"splitway/internal/engine"
	"splitway/internal/engine/singbox"
	"splitway/internal/policy"
	"splitway/internal/profile"
)

const (
	corePath = "/usr/lib/splitway/sing-box"
	runDir   = "/run/splitway"
)

var errLaunch = errors.New("ENGINE_START_FAILED: cannot start the verified engine")
var errDNSInterrupted = errors.New("tunnel DNS not published after a startup pause")

func verificationFailure(stage string) error {
	log.Print("SplitWay verification stage=", stage)
	return errVerification
}

// Run holds the session until the client disconnects or a check fails.
// Neither process output nor errors from the resolver can reach the client.
func Run(ctx context.Context, p profile.Profile, secrets engine.Secrets, plan policy.Plan, hash string, arm Arm, ctl Control) error {
	if len(hash) != 64 || engine.HashFile(corePath) != hash {
		return errLaunch
	}
	if ctl.Resolve == nil {
		ctl.Resolve = RelayAddresses(nil).Resolve
	}
	var x engine.Exit
	var start func(context.Context, string) (*nativeExit, error)
	err := startupRead(ctx, 10*time.Second, func(setup context.Context) error {
		if e := canStart(setup, nil); e != nil {
			return e
		}
		var e error
		x, start, e = prepareExit(setup, p, secrets, ctl.Resolve)
		if setup.Err() != nil {
			return setup.Err()
		}
		if e != nil || len(x.ServerIPs) == 0 {
			return errLaunch
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, errLaunch) {
			return err
		}
		return verificationFailure("preflight")
	}
	if !ApplicationsAvailable(plan) {
		return ErrApp
	}
	if start == nil && !validExit(x, plan, p.Host()) {
		return errVerification
	}
	for _, a := range x.ServerIPs {
		if !a.IsGlobalUnicast() || singbox.TunPrefix.Contains(a) || singbox.TunPrefix6.Contains(a) {
			return errVerification
		}
	}
	dir, err := os.MkdirTemp(runDir, "session-")
	if err != nil {
		return errLaunch
	}
	defer func() {
		if !errors.Is(err, ErrRouteCleanup) {
			_ = os.RemoveAll(dir)
			return
		}
		// Retain only the root-owned fingerprints for RecoverRuntime.
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if entry.Name() != "recovery.json" {
				_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
			}
		}
	}()
	var protected func(context.Context) bool
	if arm != nil {
		protected, err = arm(ctx)
		if err != nil {
			return err
		}
	}
	state := routeCheckpoint{Native: start != nil}
	if protected != nil {
		state.Owner = ctl.Owner
	}
	if state.save(dir, nil) != nil {
		return errLaunch
	}
	// PR_SET_PDEATHSIG belongs to a thread. Keep it alive until both children exit.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var tunnel *nativeExit
	if start != nil {
		deadline, finish := context.WithTimeout(ctx, 24*time.Second)
		tunnel, err = start(deadline, dir)
		finish()
		if err != nil {
			return err
		}
		defer tunnel.close()
		x = tunnel.exit
	}
	if !validExit(x, plan, p.Host()) {
		return errVerification
	}
	files := singbox.PolicyFiles{LiveRules: true, Dir: dir, ProxyStats: ctl.Traffic != nil && p.Protocol.IsProxy()}
	config, err := files.Compile(x, plan, nil)
	if err != nil || files.Update(plan) != nil {
		return errLaunch
	}
	defer clear(config)
	session := policySession{
		host: p.Host(), exit: x, files: files, config: config, checkpoint: state,
		protected: protected, tunnel: tunnel, ctl: ctl,
	}
	for attempt := 0; ; attempt++ {
		err = session.run(ctx, plan)
		if !errors.Is(err, errDNSInterrupted) {
			return err
		}
		// Retry only a lost DNS publication before Ready. The first
		// policy process has exited. Keep the original strict firewall,
		// relay addresses, client socket and any authenticated native VPN.
		// Never write resolver settings on behalf of another interface.
		if attempt != 0 || protected == nil || ctx.Err() != nil {
			return verificationFailure("resolved-pending")
		}
		check, cancel := context.WithTimeout(ctx, 5*time.Second)
		ok := ApplicationsAvailable(plan) && engine.HashFile(corePath) == hash && canRestartPolicy(check, tunnel, protected)
		cancel()
		if !ok || ctx.Err() != nil {
			return verificationFailure("policy-restart")
		}
		log.Print("SplitWay restarting policy after interrupted DNS publication")
	}
}

func canRestartPolicy(ctx context.Context, tunnel *nativeExit, protected func(context.Context) bool) bool {
	if !protected(ctx) || canStart(ctx, tunnel) != nil {
		return false
	}
	// Nothing may claim DNS after teardown. A new conflicting domain
	// precludes another attempt even if the TUN has disappeared.
	domains, err := inspect(ctx, "/usr/bin/resolvectl", "domain")
	if err != nil || strings.TrimSpace(domains) == "" {
		return false
	}
	for row := range strings.Lines(domains) {
		_, value, ok := strings.Cut(row, ":")
		if !ok || strings.TrimSpace(value) != "" {
			return false
		}
	}
	return protected(ctx) && ctx.Err() == nil
}

type policySession struct {
	host       string
	exit       engine.Exit
	files      singbox.PolicyFiles
	config     []byte
	checkpoint routeCheckpoint
	protected  func(context.Context) bool
	tunnel     *nativeExit
	ctl        Control
}

func (s policySession) run(ctx context.Context, plan policy.Plan) (result error) {
	dir, files, config := s.files.Dir, s.files, s.config
	x, protected, ctl := s.exit, s.protected, s.ctl
	var nativeDone <-chan struct{}
	if s.tunnel != nil {
		nativeDone = s.tunnel.done
	}
	lifetime, stop := context.WithCancel(ctx)
	defer stop()
	// The configuration is passed on a sealed, anonymous fd, leaving stdin
	// and stdout exclusively for SplitWay's per-outbound stats protocol.
	fd, e := unix.MemfdCreate("splitway", unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
	if e != nil {
		return errLaunch
	}
	f := os.NewFile(uintptr(fd), "config")
	defer f.Close()
	if _, e = f.Write(config); e != nil {
		return errLaunch
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return errLaunch
	}
	if _, e = unix.FcntlInt(f.Fd(), unix.F_ADD_SEALS, unix.F_SEAL_WRITE|unix.F_SEAL_GROW|unix.F_SEAL_SHRINK|unix.F_SEAL_SEAL); e != nil {
		return errLaunch
	}
	cmd := exec.CommandContext(lifetime, corePath, "run", "-c", "/proc/self/fd/3")
	cmd.ExtraFiles = []*os.File{f}
	cmd.Dir = dir
	cmd.Env = engineEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	done := make(chan struct{})
	cmd.Cancel = func() error {
		err := cmd.Process.Signal(syscall.SIGTERM)
		// A fixed WaitDelay can kill the engine mid-batch on resumption.
		// Keep the same process and let it finish its graceful shutdown.
		go teardownTimeout(done, 4*time.Second, func() { _ = cmd.Process.Kill() })
		return err
	}
	var readStats func(context.Context) (uint64, uint64, error)
	var input io.WriteCloser
	var output io.ReadCloser
	if files.ProxyStats {
		if input, e = cmd.StdinPipe(); e != nil {
			return errLaunch
		}
		defer input.Close()
		if output, e = cmd.StdoutPipe(); e != nil {
			return errLaunch
		}
		defer output.Close()
	}
	if cmd.Start() != nil {
		return errLaunch
	}
	if files.ProxyStats {
		readStats = singbox.NewStatsPipe(input, output, done)
	}
	go func() { _ = cmd.Wait(); close(done); stop() }()
	// A killed engine cannot remove its policy rules. Only remove the
	// exact rules observed during this session after the TUN disappears.
	installed := make(map[string]string)
	defer func() {
		stop()
		<-done
		if !releasePolicy(installed) {
			log.Print("SplitWay verification stage=route-cleanup")
			result = ErrRouteCleanup
		}
	}()
	// The engine creates the interface before installing routes and DNS.
	if stage := waitForNetwork(lifetime, x); stage != "" {
		if ctx.Err() != nil {
			return nil
		}
		if stage == "interrupted-dns" && lifetime.Err() == nil {
			return errDNSInterrupted
		}
		return verificationFailure(stage)
	}
	err := startupRead(lifetime, 3*time.Second, func(snapshot context.Context) error {
		for _, family := range []string{"-4", "-6"} {
			rules, e := inspect(snapshot, "/usr/sbin/ip", "-N", family, "rule", "show")
			if e != nil && snapshot.Err() != nil {
				return snapshot.Err()
			}
			if e != nil || !strings.Contains(rules, "iif "+singbox.TunName+" goto 9010") {
				return errVerification
			}
			installed[family] = rules
		}
		return nil
	})
	if err != nil {
		return verificationFailure("route-snapshot")
	}
	if s.checkpoint.save(dir, installed) != nil {
		return errLaunch
	}
	health := func() string {
		check, finish := context.WithTimeout(lifetime, 6*time.Second)
		defer finish()
		if protected != nil && !protected(check) {
			return "firewall"
		}
		if !ApplicationsAvailable(plan) {
			return "app-policy"
		}
		start := time.Now()
		if !probeRelay(check, x.DNS[0]) {
			return "relay-dns"
		}
		delay := max(time.Since(start).Milliseconds(), 1)
		if stage := networkIssue(check, x); stage != "" {
			return stage
		}
		if ctl.Delay != nil {
			ctl.Delay(delay)
		}
		return ""
	}
	// A new link can precede its upstream handshake. Repeat only this
	// initial tunnel-bound probe, with the same guard, rules and DNS checks.
	// Once connected, any failed health check still stops the session.
	stage := health()
	if stage == "relay-dns" && lifetime.Err() == nil {
		stage = health()
	}
	if lifetime.Err() != nil {
		return errVerification
	}
	if stage != "" {
		return verificationFailure(stage)
	}
	var domains policy.Resolver
	refreshDomains := func(next policy.Plan, force bool) error {
		resolved, changed, e := resolvePlan(lifetime, &domains, x, next)
		if e != nil {
			return errVerification
		}
		if force || changed {
			if files.Update(resolved) != nil {
				return errVerification
			}
		}
		return nil
	}
	if refreshDomains(plan, false) != nil || lifetime.Err() != nil {
		return verificationFailure("domain-policy")
	}
	if protected != nil && ctl.Local != nil {
		must, e := plan.Mandatory(x.DNS, x.Subnets)
		if e != nil {
			return errVerification
		}
		protected, e = ctl.Local(lifetime, plan.Captured(must))
		if e != nil {
			return e
		}
	}
	ctl.Ready()
	// CLOCK_BOOTTIME includes suspend. Never wait another full probe
	// period after resume with an old uplink or invalid DNS state.
	lastCheck, err := bootTime()
	if err != nil {
		return errVerification
	}
	samples := time.NewTicker(time.Second)
	defer samples.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-nativeDone:
			return errVerification
		case <-done:
			return errVerification
		case <-samples.C:
			now, e := bootTime()
			if e != nil {
				return errVerification
			}
			if now-lastCheck >= 10*time.Second {
				if stage := health(); stage != "" {
					return verificationFailure(stage)
				}
				if refreshDomains(plan, false) != nil {
					return verificationFailure("domain-policy")
				}
				lastCheck = now
			}
			if readStats != nil {
				if up, down, e := readStats(lifetime); e == nil {
					ctl.Traffic(up, down)
				}
			}
		case next := <-ctl.Changes:
			if !ApplicationsAvailable(next) || !validExit(x, next, s.host) {
				return errVerification
			}
			replacement, e := files.Compile(x, next, nil)
			same := e == nil && bytes.Equal(config, replacement)
			clear(replacement)
			if !same {
				return ErrReload
			}
			if refreshDomains(next, true) != nil {
				return errVerification
			}
			plan = next
			if ctl.Updated != nil {
				ctl.Updated()
			}
		}
	}
}

// Enforce a short limit even when only the child hangs. If the service
// itself wasn't scheduled for a second, allow one fresh window before
// interrupting the child. Never rerun a partially completed delete batch.
func teardownTimeout(done <-chan struct{}, budget time.Duration, expire func()) {
	last := time.Now()
	deadline := last.Add(budget)
	extended := false
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-done:
			return
		case <-tick.C:
			now := time.Now()
			if !extended && now.Sub(last) >= time.Second {
				deadline = now.Add(budget)
				extended = true
			}
			if !now.Before(deadline) {
				expire()
				return
			}
			last = now
		}
	}
}

// Wait may return before Linux has finished unregistering the TUN. Check
// both families only after it disappears. The native exit is still needed
// for a policy-only restart and will be stopped separately on disconnect.
func releasePolicy(installed map[string]string) bool {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go teardownTimeout(ctx.Done(), 3*time.Second, cancel)
	if !detachedDevices(ctx, false) {
		return false
	}
	v4 := releaseFamily(ctx, "-4", installed["-4"])
	v6 := releaseFamily(ctx, "-6", installed["-6"])
	return v4 && v6 && ctx.Err() == nil
}

func releaseFamily(ctx context.Context, family, before string) bool {
	read := func() (string, error) {
		return inspect(ctx, "/usr/sbin/ip", "-N", family, "rule", "show")
	}
	var after string
	for {
		current, err := read()
		if err != nil {
			return false
		}
		rules := sessionRules(current)
		if rules == "" {
			return true
		}
		if rules != sessionRules(before) {
			after = current
			break
		}
		// Link removal can precede the rule notification. Do not remove
		// attached rules, even if they still match the original snapshot.
		select {
		case <-ctx.Done():
			return false
		case <-time.After(50 * time.Millisecond):
		}
	}
	batch := orphanCleanup(before, after)
	if batch == "" {
		return false
	}
	del := exec.CommandContext(ctx, "/usr/sbin/ip", family, "-batch", "-") // #nosec G204 -- fixed IP family, exact session rules via stdin.
	del.Env = engineEnv()
	del.Stdin = strings.NewReader(batch)
	if del.Run() != nil {
		return false
	}
	current, err := read()
	return err == nil && sessionRules(current) == ""
}

func bootTime() (time.Duration, error) {
	var now unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &now); err != nil {
		return 0, err
	}
	return time.Duration(now.Nano()), nil
}

func engineEnv() []string {
	return []string{"PATH=/usr/bin:/usr/sbin", "LC_ALL=C", "SYSTEMD_COLORS=0", "SYSTEMD_PAGER="}
}

func inspect(ctx context.Context, path string, args ...string) (string, error) {
	switch path {
	case "/usr/bin/ping", "/usr/bin/resolvectl", "/usr/sbin/ip":
	default:
		return "", errVerification
	}
	cmd := exec.CommandContext(ctx, path, args...) // #nosec G204 -- only the above system tools, no shell.
	cmd.Env = engineEnv()
	output, err := cmd.Output()
	return string(output), err
}

func canStart(ctx context.Context, tunnel *nativeExit) error {
	interfaces, err := net.Interfaces()
	if err != nil {
		return errVerification
	}
	nativeUp := false
	for _, iface := range interfaces {
		if iface.Name == singbox.TunName {
			return errVerification
		}
		if iface.Name == exitName {
			if tunnel == nil || iface.Flags&net.FlagUp == 0 {
				return errVerification
			}
			nativeUp = true
		}
	}
	if tunnel != nil {
		select {
		case <-tunnel.done:
			return errVerification
		default:
		}
		if !nativeUp {
			return errVerification
		}
	}
	for _, family := range []string{"-4", "-6"} {
		ruleList, err := inspect(ctx, "/usr/sbin/ip", "-N", family, "rule", "show")
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errVerification
		}
		routeList, err := inspect(ctx, "/usr/sbin/ip", "-N", family, "route", "show", "table", "all")
		if err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		bound := tunnel != nil && slices.Contains(tunnel.bindings, family)
		if err != nil || !routingSpaceFree(ruleList, routeList, bound) {
			return errVerification
		}
	}
	if !usesResolved() {
		return errVerification
	}
	return nil
}
