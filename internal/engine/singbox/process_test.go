package singbox

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"splitway/internal/engine"
	"splitway/internal/engine/sidecar"
)

var fakeBin string

func TestMain(m *testing.M) {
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
