//go:build windows

package singbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"time"

	"splitway/internal/engine"
	"splitway/internal/engine/sidecar"
)

// Tester measures real delay (003 US8, FR-017): it starts the pinned sing-box with the targets
// as outbounds and asks its Clash API for one URL test each. The instance listens only on
// loopback, behind a random secret, and lives for one check.
type Tester struct {
	Bin     string // pinned splitway-core.exe
	WorkDir string // service-owned: the config holds the profiles' user ids and passwords
	// Bind names the physical adapter proxy outbounds dial from, so a check while connected
	// does not run through the tunnel; "" lets sing-box find the default adapter, nil binds
	// nothing (tests).
	Bind    func() string
	URL     string        // default TestURL
	Timeout time.Duration // per target, default 3 s

	// Overridable for tests.
	Verify    func(path string) error
	StartProc func(bin string, args ...string) (*sidecar.Process, error)
}

// NewTester returns a tester for the pinned binary.
func NewTester(bin, workDir string, lock engine.Lock, bind func() string) *Tester {
	return &Tester{Bin: bin, WorkDir: workDir, Bind: bind, Verify: lock.VerifyBinary, StartProc: sidecar.StartProcess}
}

// Delays returns the delay of every target that answered before ctx ends; a target that did
// not answer is missing from the result.
func (t *Tester) Delays(ctx context.Context, targets map[string]Target) (map[string]time.Duration, error) {
	out := map[string]time.Duration{}
	if len(targets) == 0 {
		return out, nil
	}
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	secret := hex.EncodeToString(b)
	var bind *string // nil: no binding (tests against a loopback server)
	if t.Bind != nil {
		b := t.Bind()
		bind = &b
	}
	cfg, err := testConfig(targets, bind, port, secret)
	if err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(t.WorkDir, "latency-*.json")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if _, err := f.Write(cfg); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	if err := t.Verify(t.Bin); err != nil { // re-hash before every launch, as the data plane
		return nil, err
	}
	p, err := t.StartProc(t.Bin, "run", "-c", f.Name(), "-D", t.WorkDir, "--disable-color")
	if err != nil {
		return nil, err
	}
	defer p.Stop(p.Kill)
	go func() { // drain the log; it holds no secrets but nobody reads it
		for range p.Lines() {
		}
	}()

	return requestDelays(ctx, targets, port, secret, t.URL, t.Timeout, p.Done())
}
