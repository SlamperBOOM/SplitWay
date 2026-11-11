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

	"customvpnclient/internal/engine"
	"customvpnclient/internal/profile"
)

var fakeBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "ovpn")
	if err != nil {
		panic(err)
	}
	fakeBin = filepath.Join(dir, "fakeengine.exe")
	if out, err := exec.Command("go", "build", "-o", fakeBin, "customvpnclient/tests/fakeengine").CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// mgmtServer imitates openvpn's management interface; script drives one connection.
func mgmtServer(t *testing.T, script func(w func(string), r *bufio.Reader)) int {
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
		script(func(s string) { _, _ = c.Write([]byte(s)) }, bufio.NewReader(c))
	}()
	return l.Addr().(*net.TCPAddr).Port
}

func readCmd(r *bufio.Reader) string {
	s, _ := r.ReadString('\n')
	return strings.TrimSpace(s)
}

func newTestAdapter(t *testing.T, port int, userPass bool) (*Adapter, profile.Profile, engine.Secrets) {
	t.Helper()
	a := New("openvpn.exe", t.TempDir(), engine.Lock{})
	a.Verify = func(string) error { return nil }
	a.Resolve = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("203.0.113.5")}, nil
	}
	a.StartProc = func(string, ...string) (*engine.Process, error) { return engine.StartProcess(fakeBin, "start-ok") }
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
	port := mgmtServer(t, func(w func(string), r *bufio.Reader) {
		var cmds []string
		w(">INFO:OpenVPN Management Interface Version 5\r\nENTER PASSWORD:")
		for range 4 { // password, state on, bytecount 1, hold release
			cmds = append(cmds, readCmd(r))
		}
		w(">HOLD:Waiting for hold release:0\r\n>PASSWORD:Need 'Auth' username/password\r\n")
		cmds = append(cmds, readCmd(r), readCmd(r))
		cfg, _ := os.ReadFile(filepath.Join(a.WorkDir, "openvpn.conf"))
		cmds = append(cmds, "cfg-has-key="+boolStr(strings.Contains(string(cfg), "KEYDATA")))
		_ = os.WriteFile(filepath.Join(a.WorkDir, "openvpn.log"), []byte("x PUSH: Received control message: 'PUSH_REPLY,dhcp-option DNS 10.8.0.1,ifconfig-ipv6 fd42::2/112 fd42::1,ifconfig 10.8.0.2 255.255.255.0'\n"), 0o600)
		w(">STATE:1,CONNECTED,SUCCESS,10.8.0.2,203.0.113.5,1194,,,\r\n>BYTECOUNT:100,200\r\n")
		cmds = append(cmds, readCmd(r)) // signal SIGTERM on Stop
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
	want := []string{"", "state on", "bytecount 1", "hold release", `username "Auth" "al\"ice"`, `password "Auth" "p\\ss"`, "cfg-has-key=true", "signal SIGTERM"}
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
	port := mgmtServer(t, func(w func(string), r *bufio.Reader) {
		w("ENTER PASSWORD:")
		for range 4 {
			readCmd(r)
		}
		w(">PASSWORD:Need 'Auth' username/password\r\n")
		readCmd(r)
		readCmd(r)
		w(">PASSWORD:Verification Failed: 'Auth'\r\n")
		readCmd(r)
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

func TestAdapterTimeout(t *testing.T) {
	port := mgmtServer(t, func(w func(string), r *bufio.Reader) {
		w("ENTER PASSWORD:")
		for range 5 {
			readCmd(r)
		}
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
