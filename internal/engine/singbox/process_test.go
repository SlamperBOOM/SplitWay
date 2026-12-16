package singbox

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"splitway/internal/engine"
	"splitway/internal/engine/sidecar"
)

var fakeBin string

func TestMain(m *testing.M) {
	// Use a real child and redirected pipes for the stats handshake.
	if len(os.Args) == 2 && os.Args[1] == "stats-child" {
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			fmt.Println("unrelated log line")
			fmt.Println(sc.Text(), "5209 1813")
		}
		return
	}
	dir, err := os.MkdirTemp("", "sb")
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

func supervisor(t *testing.T, mode string, ready func() bool) (*Supervisor, *[]string) {
	t.Helper()
	var args []string
	s := NewSupervisor("sing-box.exe", t.TempDir(), engine.Lock{})
	s.Verify = func(string) error { return nil }
	s.StartProc = func(_ string, a ...string) (*sidecar.Process, error) {
		args = a
		return sidecar.StartProcess(fakeBin, mode)
	}
	s.Ready = ready
	return s, &args
}

func TestSupervisorStartStop(t *testing.T) {
	var up atomic.Bool
	s, args := supervisor(t, "start-ok", up.Load)
	go func() { time.Sleep(150 * time.Millisecond); up.Store(true) }()
	exited, err := s.Start(context.Background(), []byte(`{"log":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*args, " "); !strings.HasPrefix(got, "run -c "+s.configPath()) {
		t.Fatalf("args %q", got)
	}
	if _, err := os.Stat(s.configPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("secret config left while running")
	}
	begin := time.Now()
	s.Stop()
	s.Stop()
	if time.Since(begin) > 2*time.Second {
		t.Fatal("Stop waited for a graceful exit sing-box never does")
	}
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("exited channel not closed after Stop")
	}
	if _, err := os.Stat(s.configPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("config left after Stop")
	}
}

func TestSupervisorFailures(t *testing.T) {
	t.Run("exits during start", func(t *testing.T) {
		s, _ := supervisor(t, "fail-auth", func() bool { return false })
		if _, err := s.Start(context.Background(), []byte(`{}`)); err == nil || !strings.Contains(err.Error(), "AUTH_FAILED") {
			t.Fatalf("err = %v, want exit with the last log line", err)
		}
	})
	t.Run("tun never up", func(t *testing.T) {
		s, _ := supervisor(t, "hang", func() bool { return false })
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		if _, err := s.Start(ctx, []byte(`{}`)); err == nil {
			t.Fatal("start without TUN accepted")
		}
	})
	t.Run("integrity", func(t *testing.T) {
		s, _ := supervisor(t, "start-ok", func() bool { return true })
		s.Verify = func(string) error { return engine.ErrIntegrity }
		if _, err := s.Start(context.Background(), []byte(`{}`)); !errors.Is(err, engine.ErrIntegrity) {
			t.Fatalf("err = %v, want ErrIntegrity", err)
		}
	})
	t.Run("crash after start", func(t *testing.T) {
		s, _ := supervisor(t, "exit-unexpectedly", func() bool { return true })
		exited, err := s.Start(context.Background(), []byte(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-exited:
		case <-time.After(3 * time.Second):
			t.Fatal("crash not reported")
		}
		s.Stop()
	})
}

func TestConfigCleanedOnLaunchFailure(t *testing.T) {
	s, _ := supervisor(t, "start-ok", func() bool { return true })
	s.StartProc = func(string, ...string) (*sidecar.Process, error) { return nil, errors.New("launch failed") }
	if _, err := s.Start(context.Background(), []byte("{}")); err == nil {
		t.Fatal("expected failure")
	}
	if _, err := os.Stat(s.configPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("secret config left after launch failure")
	}
}

func TestSupervisorProxyTraffic(t *testing.T) {
	s, _ := supervisor(t, "", func() bool { return true })
	defer s.Stop()
	s.StartProc = func(string, ...string) (*sidecar.Process, error) {
		return sidecar.StartProcess(os.Args[0], "stats-child")
	}
	_, raw := compile(t, Input{Exit: proxyExit, ProxyStats: true})
	first, err := s.Start(t.Context(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if up, down, err := s.ProxyTraffic(t.Context(), first); err != nil || up != 5209 || down != 1813 {
		t.Fatalf("got %d %d %v", up, down, err)
	}
	s.Stop()
	if _, _, err := s.ProxyTraffic(t.Context(), first); err == nil {
		t.Fatal("read after stop")
	}
	next, err := s.Start(t.Context(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ProxyTraffic(t.Context(), first); err == nil {
		t.Fatal("old session read new process")
	}
	if _, _, err := s.ProxyTraffic(t.Context(), next); err != nil {
		t.Fatal(err)
	}
}

func TestSupervisorStatsFallback(t *testing.T) {
	s, _ := supervisor(t, "", func() bool { return true })
	defer s.Stop()
	in := cases["proxy-blacklist"]
	_, plain := compile(t, in)
	in.ProxyStats = true
	_, raw := compile(t, in)
	checks, starts := 0, 0
	s.Ready = func() bool { return starts > 1 }
	s.Verify = func(string) error { checks++; return nil }
	s.StartProc = func(string, ...string) (*sidecar.Process, error) {
		starts++
		b, err := os.ReadFile(s.configPath())
		if err != nil {
			t.Fatal(err)
		}
		if starts == 1 {
			if string(b) != string(raw) {
				t.Fatal("unexpected initial config")
			}
			return sidecar.StartProcess(fakeBin, "unsupported")
		}
		var expected, actual any
		if json.Unmarshal(plain, &expected) != nil || json.Unmarshal(b, &actual) != nil || !reflect.DeepEqual(expected, actual) {
			t.Fatal("fallback changed more than stats")
		}
		return sidecar.StartProcess(fakeBin, "start-ok")
	}
	exited, err := s.Start(t.Context(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if checks != 2 || starts != 2 {
		t.Fatalf("checks=%d starts=%d", checks, starts)
	}
	if _, _, err := s.ProxyTraffic(t.Context(), exited); err == nil {
		t.Fatal("invented a fallback sample")
	}
	if _, err := os.Stat(s.configPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("config left after fallback")
	}
}

func TestSupervisorStatsNoRetry(t *testing.T) {
	_, raw := compile(t, Input{Exit: proxyExit, ProxyStats: true})
	s, _ := supervisor(t, "", func() bool { return false })
	defer s.Stop()
	checks := 0
	s.Verify = func(string) error { checks++; return engine.ErrIntegrity }
	if _, err := s.Start(t.Context(), raw); !errors.Is(err, engine.ErrIntegrity) || checks != 1 {
		t.Fatalf("integrity: checks=%d err=%v", checks, err)
	}
	checks = 0
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.Verify = func(string) error { checks++; return nil }
	s.StartProc = func(string, ...string) (*sidecar.Process, error) {
		cancel()
		return sidecar.StartProcess(fakeBin, "unsupported")
	}
	if _, err := s.Start(ctx, raw); err == nil || checks != 1 {
		t.Fatalf("cancellation: checks=%d err=%v", checks, err)
	}
}

// Exercise the shipped stdio protocol without changing adapters or routes.
func TestSupervisorPinnedStats(t *testing.T) {
	if _, err := os.Stat(pinnedBinary); errors.Is(err, os.ErrNotExist) {
		t.Skip("pinned core not fetched (go run ./tools/fetchengines)")
	}
	lock, err := engine.LoadLock("../../../engines/engines.lock")
	if err != nil {
		t.Fatal(err)
	}
	s := NewSupervisor(pinnedBinary, t.TempDir(), lock)
	defer s.Stop()
	cfg := `{"log":{"disabled":true},"outbounds":[{"type":"direct","tag":"vpn"}],"experimental":` + proxyStatsConfig + `}`
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	// This config has no TUN. Wait for the stats server before Start removes the config.
	s.Ready = func() bool {
		if s.stats == nil {
			return false
		}
		_, _, err := s.stats.read(ctx)
		return err == nil
	}
	exited, err := s.Start(ctx, []byte(cfg))
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if up, down, err := s.ProxyTraffic(ctx, exited); err != nil || up != 0 || down != 0 {
			t.Fatalf("idle core: %d %d %v", up, down, err)
		}
	}
}
