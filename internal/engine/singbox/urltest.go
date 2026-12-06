package singbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync"
	"time"

	"customvpnclient/internal/engine"
)

// TestURL is what the real-delay check requests: sing-box's own URL test default. The
// reported time covers the whole request through the outbound, its handshake included.
const TestURL = "https://www.gstatic.com/generate_204"

// Target is one thing the latency check measures through a throwaway sing-box.
type Target struct {
	Outbound  json.RawMessage // a proxy profile's outbound (its tag is replaced)
	Interface string          // or a direct request bound to this adapter: the connected tunnel
}

// Tester measures real delay (003 US8, FR-017): it starts the pinned sing-box with the targets
// as outbounds and asks its Clash API for one URL test each. The instance listens only on
// loopback, behind a random secret, and lives for one check.
type Tester struct {
	Bin     string // pinned sing-box.exe
	WorkDir string // service-owned: the config holds the profiles' user ids and passwords
	// Bind names the physical adapter proxy outbounds dial from, so a check while connected
	// does not run through the tunnel; "" lets sing-box find the default adapter, nil binds
	// nothing (tests).
	Bind    func() string
	URL     string        // default TestURL
	Timeout time.Duration // per target, default 3 s

	// Overridable for tests.
	Verify    func(path string) error
	StartProc func(bin string, args ...string) (*engine.Process, error)
}

// NewTester returns a tester for the pinned binary.
func NewTester(bin, workDir string, lock engine.Lock, bind func() string) *Tester {
	return &Tester{Bin: bin, WorkDir: workDir, Bind: bind, Verify: lock.VerifyBinary, StartProc: engine.StartProcess}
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

	api := "http://127.0.0.1:" + strconv.Itoa(port)
	get := func(ctx context.Context, path string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, api+path, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+secret)
		return http.DefaultClient.Do(req) //nolint:gosec // G704: loopback API of the instance started here
	}
	for ready := false; !ready; {
		select {
		case <-ctx.Done():
			return out, nil
		case <-p.Done():
			return nil, errors.New("singbox: the latency check instance exited at start")
		case <-time.After(50 * time.Millisecond):
		}
		if r, err := get(ctx, "/"); err == nil {
			_ = r.Body.Close()
			ready = r.StatusCode == http.StatusOK
		}
	}

	timeout := t.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	testURL := t.URL
	if testURL == "" {
		testURL = TestURL
	}
	q := "?url=" + url.QueryEscape(testURL) + "&timeout=" + strconv.FormatInt(timeout.Milliseconds(), 10)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for id := range targets {
		wg.Go(func() {
			r, err := get(ctx, "/proxies/"+url.PathEscape(id)+"/delay"+q)
			if err != nil {
				return
			}
			defer func() { _ = r.Body.Close() }()
			var v struct {
				Delay int64 `json:"delay"`
			}
			if r.StatusCode != http.StatusOK || json.NewDecoder(r.Body).Decode(&v) != nil || v.Delay <= 0 {
				return
			}
			mu.Lock()
			out[id] = time.Duration(v.Delay) * time.Millisecond
			mu.Unlock()
		})
	}
	wg.Wait()
	return out, nil
}

// testConfig is the throwaway instance's config: one outbound per target, tagged with the
// target's key, and the Clash API on loopback.
func testConfig(targets map[string]Target, bind *string, port int, secret string) ([]byte, error) {
	obs := make([]any, 0, len(targets))
	for id, tg := range targets {
		switch {
		case tg.Interface != "":
			obs = append(obs, map[string]any{"type": "direct", "tag": id, "bind_interface": tg.Interface})
		case len(tg.Outbound) > 0:
			var o map[string]any
			if err := json.Unmarshal(tg.Outbound, &o); err != nil {
				return nil, fmt.Errorf("singbox: latency target %s: %w", id, err)
			}
			o["tag"] = id
			obs = append(obs, o)
		default:
			return nil, fmt.Errorf("singbox: latency target %s is empty", id)
		}
	}
	route := map[string]any{}
	switch {
	case bind == nil:
	case *bind == "":
		route["auto_detect_interface"] = true
	default:
		route["default_interface"] = *bind
	}
	return json.Marshal(map[string]any{
		"log":          map[string]any{"level": "error"},
		"outbounds":    obs,
		"route":        route,
		"experimental": map[string]any{"clash_api": map[string]any{"external_controller": "127.0.0.1:" + strconv.Itoa(port), "secret": secret}},
	})
}

// freePort asks Windows for a free loopback port; sing-box binds it a moment later.
func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port, nil
}
