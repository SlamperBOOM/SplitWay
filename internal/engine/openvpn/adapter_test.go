//go:build windows

package openvpn

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"splitway/internal/engine"
	"splitway/internal/engine/sidecar"
	"splitway/internal/profile"
)

var fakeBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "ovpn")
	if err != nil {
		panic(err)
	}
	fakeBin = filepath.Join(dir, "fakeengine.exe")
	if out, err := exec.Command("go", "build", "-o", fakeBin, "splitway/tests/fakeengine").CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// fakeMgmt is one management connection as openvpn 2.7.9 behaves on it.
type fakeMgmt struct {
	t *testing.T
	c net.Conn
	r *bufio.Reader
}

func (m *fakeMgmt) w(s string) { _, _ = m.c.Write([]byte(s)) }

// cmd reads one command and fails the test if the next one is already on the wire: openvpn
// 2.7.9 mishandles commands that arrive together (lab 2026-11-28).
func (m *fakeMgmt) cmd() string {
	s := readCmd(m.r)
	_ = m.c.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if _, err := m.r.Peek(1); err == nil {
		m.t.Errorf("command sent after %q before openvpn answered it", s)
	}
	_ = m.c.SetReadDeadline(time.Time{})
	return s
}

// ok answers the last command.
func (m *fakeMgmt) ok() { m.w("SUCCESS: ok\r\n") }

// mgmtServer imitates openvpn's management interface; script drives one connection.
func mgmtServer(t *testing.T, script func(m *fakeMgmt)) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		script(&fakeMgmt{t: t, c: c, r: bufio.NewReader(c)})
	}()
	return l.Addr().(*net.TCPAddr).Port
}

func readCmd(r *bufio.Reader) string {
	s, _ := r.ReadString('\n')
	return strings.TrimSpace(s)
}

func newTestAdapter(t *testing.T, port int, userPass bool) (*Adapter, profile.Profile, engine.Secrets) {
	t.Helper()
	a := New("openvpn.exe", "tapctl.exe", t.TempDir(), engine.Lock{})
	a.Verify = func(string) error { return nil }
	// The test server lives in this test process instead of the fake engine.
	a.managementOwner = func(net.Conn) (int, error) { return a.proc.PID(), nil }
	a.EnsureAdapter = func(context.Context) error { return nil }
	a.adapterExists = func(context.Context) (bool, error) { return false, nil }
	a.renameProfile = nil
	a.Resolve = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("203.0.113.5")}, nil
	}
	a.StartProc = func(string, ...string) (*sidecar.Process, error) {
		// openvpn.exe reads its config, keys included, at launch.
		if cfg, _ := os.ReadFile(filepath.Join(a.WorkDir, "openvpn.conf")); !strings.Contains(string(cfg), "BEGIN") {
			t.Error("openvpn.exe launched without its config")
		}
		return sidecar.StartProcess(fakeBin, "start-ok")
	}
	a.PickPort = func() (int, error) { return port, nil }
	s := settings()
	sec := engine.Secrets{profile.SecretKey: "-----BEGIN PRIVATE KEY-----\nKEYDATA\n-----END PRIVATE KEY-----"}
	if userPass {
		s.UserPass = true
		s.Config = strings.Replace(s.Config, "nobind", "nobind\nauth-user-pass", 1)
		sec[profile.SecretUsername], sec[profile.SecretPassword] = `al"ice`, `p\ss`
	}
	raw, _ := json.Marshal(s)
	return a, profile.Profile{Protocol: profile.OpenVPN, Settings: raw}, sec
}

func TestAdapterConnectTrafficStop(t *testing.T) {
	var a *Adapter
	got := make(chan []string, 1)
	port := mgmtServer(t, func(m *fakeMgmt) {
		var cmds []string
		// Real openvpn 2.7.9 dialogue (lab logs 2026-11-27/28).
		m.w("ENTER PASSWORD:")
		cmds = append(cmds, m.cmd())
		m.w("SUCCESS: password is correct\r\n>INFO:OpenVPN Management Interface Version 6\r\n>HOLD:Waiting for hold release:0\r\n")
		for range 3 { // state on, bytecount 1, hold release: one at a time
			cmds = append(cmds, m.cmd())
			m.ok()
		}
		m.w(">PASSWORD:Need 'Auth' username/password\r\n")
		for range 2 {
			cmds = append(cmds, m.cmd())
			m.ok()
		}
		// Once the management interface answers, openvpn.exe has parsed the config: the copy with
		// the private key must be gone (V14, 002 lab run 2026-12-02).
		_, err := os.Stat(filepath.Join(a.WorkDir, "openvpn.conf"))
		cmds = append(cmds, "cfg-removed="+boolStr(errors.Is(err, os.ErrNotExist)))
		_ = os.WriteFile(filepath.Join(a.WorkDir, "openvpn.log"), []byte("x PUSH: Received control message: 'PUSH_REPLY,dhcp-option DNS 10.8.0.1,ifconfig-ipv6 fd42::2/112 fd42::1,ifconfig 10.8.0.2 255.255.255.0'\n"), 0o600)
		m.w(">STATE:1,CONNECTED,SUCCESS,10.8.0.2,203.0.113.5,1194,,,\r\n>BYTECOUNT:100,200\r\n")
		cmds = append(cmds, readCmd(m.r)) // signal SIGTERM on Stop
		got <- cmds
	})
	a, p, sec := newTestAdapter(t, port, true)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := a.Prepare(ctx, p, sec); err != nil {
		t.Fatal(err)
	}
	x, err := a.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if x.Interface != DCOAdapter || !x.HasIPv6 || len(x.DNS) != 1 || x.DNS[0].String() != "10.8.0.1" || x.ServerIPs[0].String() != "203.0.113.5" {
		t.Fatalf("exit %+v", x)
	}
	var sawUp, sawBytes bool
	for deadline := time.After(3 * time.Second); !sawBytes; {
		select {
		case e := <-a.Events():
			sawUp = sawUp || (e.Kind == engine.StateChanged && e.Up)
			sawBytes = sawBytes || (e.Kind == engine.Traffic && e.BytesDown == 100 && e.BytesUp == 200)
		case <-deadline:
			t.Fatal("no traffic event")
		}
	}
	if !sawUp {
		t.Fatal("no Up event")
	}
	if err := a.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	cmds := <-got
	pw, _ := os.ReadFile(filepath.Join(a.WorkDir, "openvpn.mgmt"))
	want := []string{"", "state on", "bytecount 1", "hold release", `username "Auth" "al\"ice"`, `password "Auth" "p\\ss"`, "cfg-removed=true", "signal SIGTERM"}
	for i, w := range want {
		if i == 0 {
			continue // the random management password, checked below
		}
		if cmds[i] != w {
			t.Errorf("command %d = %q, want %q", i, cmds[i], w)
		}
	}
	if len(cmds[0]) != 32 {
		t.Errorf("management password %q is not 16 random bytes", cmds[0])
	}
	if len(pw) != 0 {
		t.Error("management password file left after Stop")
	}
	if _, err := os.Stat(filepath.Join(a.WorkDir, "openvpn.conf")); !errors.Is(err, os.ErrNotExist) {
		t.Error("config with the private key left after Stop")
	}
}

func TestAdapterAuthFailed(t *testing.T) {
	port := mgmtServer(t, func(m *fakeMgmt) {
		m.w("ENTER PASSWORD:")
		m.cmd()
		m.w("SUCCESS: password is correct\r\n>HOLD:Waiting for hold release:0\r\n")
		for range 3 {
			m.cmd()
			m.ok()
		}
		m.w(">PASSWORD:Need 'Auth' username/password\r\n")
		for range 2 {
			m.cmd()
			m.ok()
		}
		m.w(">PASSWORD:Verification Failed: 'Auth'\r\n")
		readCmd(m.r)
	})
	a, p, sec := newTestAdapter(t, port, true)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := a.Prepare(ctx, p, sec); err != nil {
		t.Fatal(err)
	}
	_, err := a.Start(ctx)
	if engine.CodeOf(err) != engine.AuthFailed {
		t.Fatalf("err = %v, want AUTH_FAILED", err)
	}
	if _, err := os.Stat(filepath.Join(a.WorkDir, "openvpn.conf")); !errors.Is(err, os.ErrNotExist) {
		t.Error("config left after failed start")
	}
}

// The management state stream can miss CONNECTED; the log line still completes the start.
func TestAdapterConnectedViaLog(t *testing.T) {
	var a *Adapter
	port := mgmtServer(t, func(m *fakeMgmt) {
		m.w("ENTER PASSWORD:")
		m.cmd()
		m.w("SUCCESS: password is correct\r\n>HOLD:Waiting for hold release:0\r\n")
		for range 3 {
			m.cmd()
			m.ok()
		}
		_ = os.WriteFile(filepath.Join(a.WorkDir, "openvpn.log"), []byte("x PUSH: Received control message: 'PUSH_REPLY,dhcp-option DNS 94.140.14.14'\nx Initialization Sequence Completed\n"), 0o600)
		readCmd(m.r) // signal SIGTERM on Stop
	})
	a, p, sec := newTestAdapter(t, port, false)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := a.Prepare(ctx, p, sec); err != nil {
		t.Fatal(err)
	}
	x, err := a.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if x.DNS[0].String() != "94.140.14.14" {
		t.Fatalf("exit %+v", x)
	}
	_ = a.Stop(ctx)
}

func TestAdapterTimeout(t *testing.T) {
	port := mgmtServer(t, func(m *fakeMgmt) {
		m.w("ENTER PASSWORD:")
		m.cmd()
		m.w("SUCCESS: password is correct\r\n>HOLD:Waiting for hold release:0\r\n")
		for range 3 {
			m.cmd()
			m.ok()
		}
		readCmd(m.r) // signal SIGTERM after the deadline
	})
	a, p, sec := newTestAdapter(t, port, false)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := a.Prepare(context.Background(), p, sec); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Start(ctx); engine.CodeOf(err) != engine.ServerUnreachable {
		t.Fatalf("err = %v, want SERVER_UNREACHABLE", err)
	}
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// The client's own DCO adapter is created before openvpn.exe starts; if that fails, nothing runs.
func TestAdapterEnsuresOwnAdapter(t *testing.T) {
	a, p, sec := newTestAdapter(t, 1, false)
	started := false
	a.StartProc = func(string, ...string) (*sidecar.Process, error) {
		started = true
		return nil, errors.New("must not start")
	}
	a.EnsureAdapter = func(context.Context) error { return errors.New("tapctl: access denied") }
	if _, err := a.Prepare(context.Background(), p, sec); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Start(context.Background()); engine.CodeOf(err) != engine.EngineStartFailed || !strings.Contains(err.Error(), "Splitway-OpenVPN") {
		t.Fatalf("err = %v, want ENGINE_START_FAILED naming the adapter", err)
	}
	if started {
		t.Fatal("openvpn.exe started without its adapter")
	}
}

func TestEnsureAdapterVerifiesTapctl(t *testing.T) {
	a := New("openvpn.exe", "tapctl.exe", t.TempDir(), engine.Lock{})
	a.Verify = func(p string) error {
		if p == "tapctl.exe" {
			return engine.ErrIntegrity
		}
		return nil
	}
	a.adapterExists = func(context.Context) (bool, error) { return false, nil }
	ran := false
	a.runTapctl = func(context.Context, string, ...string) error { ran = true; return nil }
	if err := a.ensureAdapter(context.Background()); !errors.Is(err, engine.ErrIntegrity) || ran {
		t.Fatalf("ensureAdapter with a tampered tapctl.exe: err %v, ran %v", err, ran)
	}
	a.Verify = func(string) error { return nil }
	var args []string
	a.runTapctl = func(_ context.Context, _ string, x ...string) error {
		args = x
		a.adapterExists = func(context.Context) (bool, error) { return true, nil }
		return nil
	}
	if err := a.ensureAdapter(context.Background()); err != nil || strings.Join(args, " ") != "create --hwid ovpn-dco --name Splitway-OpenVPN" {
		t.Fatalf("ensureAdapter: err %v, args %v", err, args)
	}
	args = nil
	a.adapterExists = func(context.Context) (bool, error) { return true, nil }
	if err := a.ensureAdapter(context.Background()); err != nil || args != nil {
		t.Fatalf("existing adapter recreated: err %v, args %v", err, args)
	}
}

// fakeTapctl is a tapctl that creates and deletes the adapter after a few list calls, like the
// real one, whose adapter can outlive the command briefly.
type fakeTapctl struct {
	present bool
	lag     int // list calls before a create or delete shows
	pending int
	want    bool
	calls   []string
}

func (f *fakeTapctl) list(context.Context) (bool, error) {
	if f.pending > 0 {
		if f.pending--; f.pending == 0 {
			f.present = f.want
		}
	}
	return f.present, nil
}

func (f *fakeTapctl) run(_ context.Context, _ string, args ...string) error {
	f.calls = append(f.calls, strings.Join(args, " "))
	f.want = args[0] == "create"
	if f.pending = f.lag; f.lag == 0 {
		f.present = f.want
	}
	return nil
}

func tapctlAdapter(t *testing.T, f *fakeTapctl) *Adapter {
	t.Helper()
	a := New("openvpn.exe", "tapctl.exe", t.TempDir(), engine.Lock{})
	a.Verify = func(string) error { return nil }
	a.adapterExists, a.runTapctl = f.list, f.run
	a.adapterWait, a.adapterPoll = time.Second, time.Millisecond
	return a
}

func TestOpenVPNSessionsReuseAdapter(t *testing.T) {
	f := &fakeTapctl{lag: 3}
	a := tapctlAdapter(t, f)
	ctx := context.Background()
	var cleared int
	a.resetAdapter = func() error { cleared++; return nil }
	if err := a.Release(ctx); err != nil || cleared != 0 {
		t.Fatalf("release before first connection: resets %d, err %v", cleared, err)
	}
	if err := a.ensureAdapter(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.Release(ctx); err != nil {
		t.Fatal(err)
	}
	// The service creates a new Go adapter instance for a new session.
	if err := tapctlAdapter(t, f).ensureAdapter(ctx); err != nil {
		t.Fatal(err)
	}
	if !f.present || cleared != 1 || len(f.calls) != 1 || f.calls[0] != "create --hwid ovpn-dco --name Splitway-OpenVPN" {
		t.Fatalf("present %v, resets %d, tapctl calls %v", f.present, cleared, f.calls)
	}
}

func TestAdapterListErrorDoesNotCreateDevice(t *testing.T) {
	f := &fakeTapctl{}
	a := tapctlAdapter(t, f)
	listError := errors.New("tapctl list failed")
	a.adapterExists = func(context.Context) (bool, error) { return false, listError }
	if err := a.ensureAdapter(context.Background()); !errors.Is(err, listError) || len(f.calls) != 0 {
		t.Fatalf("ensureAdapter: err %v, tapctl calls %v", err, f.calls)
	}
}

// ensureAdapter waits until the created adapter is listed.
func TestEnsureAdapterWaitsForAdapter(t *testing.T) {
	f := &fakeTapctl{lag: 3}
	a := tapctlAdapter(t, f)
	if err := a.ensureAdapter(context.Background()); err != nil || !f.present {
		t.Fatalf("err %v, present %v", err, f.present)
	}
	f = &fakeTapctl{lag: 1 << 30}
	a = tapctlAdapter(t, f)
	a.adapterWait = 50 * time.Millisecond
	if err := a.ensureAdapter(context.Background()); err == nil || !strings.Contains(err.Error(), "not listed") {
		t.Fatalf("err %v, want a timeout", err)
	}
}

// Without the driver package the connect fails with DRIVER_MISSING and tapctl never runs.
func TestEnsureAdapterDriverMissing(t *testing.T) {
	f := &fakeTapctl{}
	a := tapctlAdapter(t, f)
	a.DriverInstalled = func() bool { return false }
	err := a.ensureAdapter(context.Background())
	if engine.CodeOf(err) != engine.DriverMissing || f.calls != nil {
		t.Fatalf("err %v, calls %v", err, f.calls)
	}
	// Start passes the code through to the session.
	b, p, sec := newTestAdapter(t, 1, false)
	b.EnsureAdapter = a.ensureAdapter
	if _, err := b.Prepare(context.Background(), p, sec); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Start(context.Background()); engine.CodeOf(err) != engine.DriverMissing {
		t.Fatalf("Start err %v, want DRIVER_MISSING", err)
	}
	// An existing adapter needs no driver check.
	f.present = true
	if err := a.ensureAdapter(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestUnverifiedManagementConnectionGetsNoPassword(t *testing.T) {
	for _, tc := range []struct {
		name  string
		owner func(net.Conn) (int, error)
	}{
		{"mismatch", func(net.Conn) (int, error) { return os.Getpid(), nil }},
		{"unknown", func(net.Conn) (int, error) { return 0, os.ErrPermission }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := make(chan int, 1)
			port := mgmtServer(t, func(m *fakeMgmt) {
				m.w("ENTER PASSWORD:")
				n, _ := m.c.Read(make([]byte, 1))
				got <- n
			})
			a, p, secrets := newTestAdapter(t, port, true)
			a.managementOwner = tc.owner
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if _, err := a.Prepare(ctx, p, secrets); err != nil {
				t.Fatal(err)
			}
			if _, err := a.Start(ctx); engine.CodeOf(err) != engine.EngineStartFailed {
				t.Fatalf("unverified management endpoint: %v", err)
			}
			select {
			case n := <-got:
				if n != 0 {
					t.Fatal("data sent before identifying the child")
				}
			case <-ctx.Done():
				t.Fatal("unverified connection not closed")
			}
		})
	}
}

func TestManagementOwnerUsesServerEndOfConnection(t *testing.T) {
	ready := make(chan struct{})
	defer close(ready)
	port := mgmtServer(t, func(*fakeMgmt) { <-ready })
	d := net.Dialer{Timeout: 3 * time.Second}
	c, err := d.DialContext(t.Context(), "tcp4", (&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}).String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if pid, err := managementOwnerPID(c); err != nil || pid != os.Getpid() {
		t.Fatalf("owner %d, want test process: %v", pid, err)
	}
}

func TestPrepareResolvesCanonicalOpenVPNRemotes(t *testing.T) {
	a, p, secrets := newTestAdapter(t, 0, false)
	s := settings()
	s.Remotes[0].Host = "stale.example"
	p.Settings, _ = json.Marshal(s)
	var resolved string
	a.Resolve = func(_ context.Context, host string) ([]netip.Addr, error) {
		resolved = host
		return []netip.Addr{netip.MustParseAddr("203.0.113.5")}, nil
	}
	if _, err := a.Prepare(t.Context(), p, secrets); err != nil {
		t.Fatal(err)
	}
	if resolved != "vpn.example.com" {
		t.Fatal("adapter resolved stale remote metadata instead of the canonical configuration")
	}
}

func TestReleaseCancelled(t *testing.T) {
	a := tapctlAdapter(t, &fakeTapctl{present: true})
	a.resetAdapter = func() error {
		t.Fatal("cleared adapter after cancellation")
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := a.Release(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Release error %v, want cancellation", err)
	}
}
