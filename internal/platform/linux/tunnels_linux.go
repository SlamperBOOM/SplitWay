//go:build linux && !android

package linux

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/amnezia-vpn/amneziawg-go/v3/conn"
	"github.com/amnezia-vpn/amneziawg-go/v3/device"
	"github.com/amnezia-vpn/amneziawg-go/v3/tun"

	"splitway/internal/engine"
	"splitway/internal/engine/awg"
	"splitway/internal/engine/singbox"
	"splitway/internal/profile"
)

// The second TUN carries only sockets explicitly bound by the data plane.
// Table 2322 never gets an unqualified default policy rule.
type nativeExit struct {
	exit        engine.Exit
	done        <-chan struct{}
	closeDevice func()
	bindings    []string
}

func (n *nativeExit) close() {
	if n == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, family := range n.bindings {
		_, _ = inspect(ctx, "/usr/sbin/ip", family, "rule", "del", "priority", exitPriority, "oif", exitName, "lookup", exitTable)
	}
	// The private routes belong to the device and disappear with it.
	if n.closeDevice != nil {
		n.closeDevice()
	}
}

func (n *nativeExit) configure(ctx context.Context, addrs []netip.Prefix) error {
	ip := func(args ...string) error { _, e := inspect(ctx, "/usr/sbin/ip", args...); return e }
	for _, pr := range addrs {
		args := []string{"address", "add", pr.String(), "dev", exitName, "noprefixroute"}
		if pr.Addr().Is6() {
			args = append(args, "nodad")
		}
		if ip(args...) != nil {
			return errLaunch
		}
	}
	if ip("link", "set", "dev", exitName, "up") != nil {
		return errLaunch
	}
	for _, family := range []string{"-4", "-6"} {
		if family == "-6" && !n.exit.HasIPv6 {
			continue
		}
		if ip(family, "route", "add", "default", "dev", exitName, "table", exitTable) != nil {
			return errLaunch
		}
		if ip(family, "rule", "add", "priority", exitPriority, "oif", exitName, "lookup", exitTable) != nil {
			return errLaunch
		}
		n.bindings = append(n.bindings, family)
	}
	return nil
}

func startWireGuard(ctx context.Context, p profile.Profile, values engine.Secrets, ips []netip.Addr) (*nativeExit, error) {
	var s profile.AWGSettings
	if json.Unmarshal(p.Settings, &s) != nil {
		return nil, errProfile
	}
	x, err := vpnExit(ips, s.DNS, s.Address)
	if err != nil {
		return nil, err
	}
	server := firstIP(ips, "")
	config, err := awg.BuildUAPI(s, values, netip.AddrPortFrom(server, s.Peer.Endpoint.Port))
	if err != nil || !server.IsValid() {
		return nil, errProfile
	}
	mtu := s.MTU
	if mtu == 0 {
		linkMTU := 0
		if route, e := inspect(ctx, "/usr/sbin/ip", "-j", "route", "get", server.String()); e == nil {
			var records []struct{ Dev string }
			if json.Unmarshal([]byte(route), &records) == nil && len(records) > 0 {
				if iface, e := net.InterfaceByName(records[0].Dev); e == nil {
					linkMTU = iface.MTU
				}
			}
		}
		mtu = awg.TunnelMTU(linkMTU, server.Is6())
	}
	t, err := tun.CreateTUN(exitName, mtu)
	if err != nil {
		return nil, errLaunch
	}
	d := device.NewDevice(t, conn.NewStdNetBind(), &device.Logger{Verbosef: device.DiscardLogf, Errorf: device.DiscardLogf})
	n := &nativeExit{exit: x, closeDevice: d.Close, done: d.Wait()}
	if d.IpcSet(config) != nil || n.configure(ctx, s.Address) != nil || d.Up() != nil {
		n.close()
		return nil, errLaunch
	}
	return n, nil
}

// The package carries an unmodified, pinned Ubuntu amd64 CLI. Never fall
// back to PATH, a system OpenVPN installation, or a profile-supplied path.
const (
	openVPNBinary = "/usr/lib/splitway/openvpn"
	openVPNHash   = "db7640c3fa4b694a029b3507fd45b9a362a7b6a63e8e4d3431327544dbbe29a6"
)

func verifiedOpenVPN() bool {
	st, err := os.Lstat(openVPNBinary)
	return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0022 == 0 &&
		st.Mode().Perm()&0100 != 0 && st.Sys().(*syscall.Stat_t).Uid == 0 &&
		engine.HashFile(openVPNBinary) == openVPNHash
}

// Configuration arrives on stdin. The daemon never executes a profile's
// routing directives, scripts, or configuration file paths.
func startOpenVPN(ctx context.Context, dir, config string, servers []netip.Addr) (*nativeExit, error) {
	if !verifiedOpenVPN() {
		return nil, errLaunch
	}
	life, stop := context.WithCancel(context.Background())
	cmd := exec.CommandContext(life, openVPNBinary, "--config", "stdin", "--dev", exitName, "--dev-type", "tun",
		"--disable-dco", "--route-nopull", "--ifconfig-noexec", "--route-noexec", "--script-security", "0", "--pull-filter", "ignore", "redirect-gateway",
		"--connect-retry-max", "1", "--remap-usr1", "SIGTERM", "--auth-retry", "none", "--verb", "4")
	cmd.Dir = dir
	cmd.Env = engineEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	cmd.Stdin = strings.NewReader(config)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 3 * time.Second
	out, e := cmd.StdoutPipe()
	if e != nil {
		stop()
		return nil, errLaunch
	}
	cmd.Stderr = cmd.Stdout
	if e = cmd.Start(); e != nil {
		stop()
		return nil, errLaunch
	}
	done := make(chan struct{})
	type link struct {
		addrs []netip.Prefix
		dns   []netip.Addr
	}
	ready := make(chan link, 1)
	authRejected := false // written by the reader, read only after done closes
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(out)
		scanner.Buffer(make([]byte, 4096), 256*1024)
		var cfg link
		for scanner.Scan() {
			line := scanner.Text()
			if strings.Contains(line, "AUTH: Received control message: AUTH_FAILED") {
				authRejected = true
			}
			if strings.Contains(line, "PUSH_REPLY,") {
				cfg.addrs, cfg.dns = openVPNAddresses(line)
			}
			if strings.Contains(line, "Initialization Sequence Completed") {
				select {
				case ready <- cfg:
				default:
				}
			}
		}
		if scanner.Err() != nil {
			stop()
		}
		_ = cmd.Wait()
	}()
	n := &nativeExit{done: done, closeDevice: func() { stop(); <-done }}
	select {
	case <-done:
		stop()
		if authRejected {
			return nil, ErrAuth
		}
		return nil, errLaunch
	case <-ctx.Done():
		n.close()
		return nil, errLaunch
	case cfg := <-ready:
		x, err := vpnExit(servers, cfg.dns, cfg.addrs)
		n.exit = x
		if err != nil || n.configure(ctx, cfg.addrs) != nil {
			n.close()
			return nil, errLaunch
		}
		return n, nil
	}
}

func prepareExit(ctx context.Context, p profile.Profile, values engine.Secrets, resolve resolver) (engine.Exit, func(context.Context, string) (*nativeExit, error), error) {
	if p.Protocol.IsProxy() {
		x, e := singbox.NewProxy(resolve).Prepare(ctx, p, values)
		return x, nil, e
	}
	if p.Protocol == profile.AmneziaWG {
		ips, err := resolve(ctx, p.Host())
		if err != nil || len(ips) == 0 {
			return engine.Exit{}, nil, errLaunch
		}
		return engine.Exit{ServerIPs: ips}, func(ctx context.Context, _ string) (*nativeExit, error) { return startWireGuard(ctx, p, values, ips) }, nil
	}
	if p.Protocol != profile.OpenVPN {
		return engine.Exit{}, nil, errProfile
	}
	config, ips, err := openVPNInput(ctx, p, values, resolve)
	if err != nil {
		return engine.Exit{}, nil, err
	}
	return engine.Exit{ServerIPs: ips}, func(ctx context.Context, dir string) (*nativeExit, error) { return startOpenVPN(ctx, dir, config, ips) }, nil
}
