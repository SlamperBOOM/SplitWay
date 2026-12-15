package singbox

import (
	"context"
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
	tmu   sync.Mutex // guards tail
	tail  []string
}

// NewSupervisor returns a supervisor for the pinned binary.
func NewSupervisor(bin, workDir string, lock engine.Lock) *Supervisor {
	return &Supervisor{
		Bin: bin, WorkDir: workDir, Verify: lock.VerifyBinary, StartProc: sidecar.StartProcess,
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
	s.tmu.Lock()
	s.tail = nil
	s.tmu.Unlock()
	go s.collect(p, s.stats)
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-p.Done():
			s.proc, s.stats = nil, nil
			return nil, fmt.Errorf("%w: %s", errEarlyExit, s.lastLines())
		case <-ctx.Done():
			s.stopLocked()
			return nil, fmt.Errorf("singbox: TUN not up before deadline: %s", s.lastLines())
		case <-t.C:
			if s.Ready() {
				return p.Done(), nil
			}
		}
	}
}

// collect keeps only known, non-sensitive failure labels. The configuration may contain keys.
func (s *Supervisor) collect(p *sidecar.Process, stats *statsReader) {
	for line := range p.Lines() {
		if stats != nil && strings.HasPrefix(line, statsPrefix) {
			stats.receive(line)
			continue
		}
		if strings.Contains(line, "AUTH_FAILED") {
			line = "AUTH_FAILED"
		} else {
			continue
		}
		s.tmu.Lock()
		if s.tail = append(s.tail, line); len(s.tail) > 5 {
			s.tail = s.tail[1:]
		}
		s.tmu.Unlock()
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

func (s *Supervisor) lastLines() string {
	time.Sleep(50 * time.Millisecond) // let the final lines after an exit arrive
	s.tmu.Lock()
	defer s.tmu.Unlock()
	return strings.Join(s.tail, " | ")
}

// Stop kills sing-box; Windows removes its TUN adapter and routes with it (spikes S-2, S-4).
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
