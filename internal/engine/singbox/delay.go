package singbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"splitway/internal/engine"
)

// TestURL is what the real-delay check requests: sing-box's own URL test default. The
// reported time covers the whole request through the outbound, its handshake included.
const TestURL = "https://www.gstatic.com/generate_204"

// Target is one thing the latency check measures through a throwaway sing-box.
type Target = engine.LatencyTarget

func requestDelays(ctx context.Context, targets map[string]Target, port int, secret, probeURL string, requestTimeout time.Duration, done <-chan struct{}) (map[string]time.Duration, error) {
	out := make(map[string]time.Duration)
	api := "http://127.0.0.1:" + strconv.Itoa(port)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(ctx context.Context, path string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, api+path, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+secret)
		return client.Do(req) //nolint:gosec // G704: loopback API of the instance started here
	}
	for ready := false; !ready; {
		select {
		case <-ctx.Done():
			return out, nil
		case <-done:
			return nil, errors.New("singbox: the latency check instance exited at start")
		case <-time.After(50 * time.Millisecond):
		}
		if r, err := get(ctx, "/"); err == nil {
			_ = r.Body.Close()
			ready = r.StatusCode == http.StatusOK
		}
	}

	timeout := requestTimeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	testURL := probeURL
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

// freePort asks the kernel for a free loopback port; sing-box binds it a moment later.
func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port, nil
}
