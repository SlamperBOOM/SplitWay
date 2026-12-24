//go:build windows

package singbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"splitway/internal/engine"
	"splitway/internal/engine/sidecar"
	"splitway/internal/platform/windows"
)

// Supervisor runs the pinned sing-box data plane.
type Supervisor struct {
	Bin     string // pinned splitway-core.exe
	WorkDir string // service-owned, SYSTEM/Administrators-only

	// Overridable for tests.
	Verify    func(path string) error
	StartProc func(bin string, args ...string) (*sidecar.Process, error)
	Ready     func() bool // the TUN adapter exists

	mu    sync.Mutex
	proc  *sidecar.Process
	stats *statsReader
}

// NewSupervisor returns a supervisor for the pinned binary.
func NewSupervisor(bin, workDir string, lock engine.Lock) *Supervisor {
	return &Supervisor{
		Bin: bin, WorkDir: workDir, Verify: lock.VerifyBinary, StartProc: sidecar.StartStreamingProcess,
		Ready: func() bool { _, err := windows.AliasToLUID(TunName); return err == nil },
	}
}

var errEarlyExit = errors.New("singbox: exited during start")

func (s *Supervisor) configPath() string { return filepath.Join(s.WorkDir, "sing-box.json") }

// Start writes config, verifies the binary, launches sing-box, and returns when the TUN
// adapter is up. Exited is closed if sing-box later dies.
func (s *Supervisor) Start(ctx context.Context, config []byte) (exited <-chan struct{}, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.proc != nil {
		return nil, errors.New("singbox: already running")
	}
	defer func() {
		if e := os.Remove(s.configPath()); e != nil && !errors.Is(e, os.ErrNotExist) {
			s.stopLocked()
			exited = nil
			err = errors.Join(err, fmt.Errorf("remove temporary data plane config: %w", e))
		}
	}()
	plain := withoutStats(config)
	exited, err = s.launchLocked(ctx, config, plain != nil)
	if plain != nil && errors.Is(err, errEarlyExit) && ctx.Err() == nil {
		// Older cores can reject the optional extension before bringing up
		// the TUN. Retry once with the same routes, checks and deadline.
		return s.launchLocked(ctx, plain, false)
	}
	return exited, err
}

func (s *Supervisor) launchLocked(ctx context.Context, config []byte, withStats bool) (<-chan struct{}, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.WriteFile(s.configPath(), config, 0o600); err != nil {
		return nil, err
	}
	if err := s.Verify(s.Bin); err != nil { // rule 6: re-hash before every launch
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, err := s.StartProc(s.Bin, "run", "-c", s.configPath(), "-D", s.WorkDir, "--disable-color")
	if err != nil {
		return nil, err
	}
	s.proc = p
	if withStats {
		s.stats = newStatsReader(p.Stdin(), p.Done())
	}
	// The old Wintun alias can survive Kill. Only this child's startup
	// message proves it has read the config and finished initializing.
	started := make(chan struct{})
	result := make(chan string, 1)
	go collect(p, s.stats, started, result)
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-p.Done():
			s.proc, s.stats = nil, nil
			return nil, fmt.Errorf("%w (%v): %s", errEarlyExit, p.ExitErr(), startupLabel(result))
		case <-ctx.Done():
			s.stopLocked()
			return nil, fmt.Errorf("singbox: waiting for startup (started=%t, tun=%t): %w", started == nil, s.Ready(), ctx.Err())
		case <-started:
			started = nil
		case <-t.C:
			if started == nil && s.Ready() {
				select {
				case <-p.Done():
					continue
				default:
					return p.Done(), nil
				}
			}
		}
	}
}

// Never retain arbitrary core output: it can contain addresses or credentials.
func collect(p *sidecar.Process, stats *statsReader, started chan struct{}, result chan<- string) {
	label := "no recognized diagnostic"
	for line := range p.Lines() {
		switch {
		case stats != nil && strings.HasPrefix(line, statsPrefix):
			stats.receive(line)
		case started != nil && strings.Contains(line, "INFO sing-box started (") && strings.HasSuffix(line, "s)"):
			close(started)
			started = nil
		case strings.Contains(line, "AUTH_FAILED"):
			label = "AUTH_FAILED"
		case strings.Contains(line, "read config"):
			label = "config read failed"
		case strings.Contains(line, "decode config"):
			label = "config decode failed"
		case strings.Contains(line, "FATAL") && strings.Contains(line, "tun"):
			label = "TUN initialization failed"
		case strings.Contains(line, "FATAL"):
			label = "core fatal error"
		}
	}
	result <- label
}

func startupLabel(result <-chan string) string {
	// Wait for the pipe reader, bounded in case a descendant holds the pipe.
	select {
	case label := <-result:
		return label
	case <-time.After(500 * time.Millisecond):
		return "output drain timeout"
	}
}

// ProxyTraffic returns the vpn counters only for the process identified by
// Start's exit channel. Never wait for pipe I/O while holding the lifecycle lock.
func (s *Supervisor) ProxyTraffic(ctx context.Context, exited <-chan struct{}) (uint64, uint64, error) {
	if !s.mu.TryLock() {
		return 0, 0, errStatsUnavailable
	}
	stats := s.stats
	s.mu.Unlock()
	if stats == nil || stats.done != exited {
		return 0, 0, errStatsUnavailable
	}
	up, down, err := stats.read(ctx)
	select {
	case <-exited:
		return 0, 0, errStatsUnavailable
	case <-ctx.Done():
		return 0, 0, ctx.Err()
	default:
		return up, down, err
	}
}

// Stop waits for sing-box to exit. Windows may remove its adapter later.
// Idempotent.
func (s *Supervisor) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopLocked()
}

func (s *Supervisor) stopLocked() {
	if s.proc != nil {
		p := s.proc
		p.Stop(p.Kill)
		s.proc, s.stats = nil, nil
	}
	_ = os.Remove(s.configPath())
}

// withoutStats only strips the exact extension produced by Compile. Preserve
// opaque outbound options, including numeric values, as raw JSON.
func withoutStats(raw []byte) []byte {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil
	}
	ext, err := json.Marshal(fields["experimental"])
	if err != nil || string(ext) != proxyStatsConfig {
		return nil
	}
	delete(fields, "experimental")
	b, err := json.Marshal(fields)
	if err != nil {
		return nil
	}
	return b
}
