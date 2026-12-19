package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"splitway/internal/store"
)

func TestDownloadRequiresCurrentOffer(t *testing.T) {
	var r releaseState
	offer := &ReleaseOffer{Version: "1.2.3"}
	r.offer = offer
	if _, err := r.beginDownload(t.Context(), offer.Version); err == nil {
		t.Fatal("allowed download without signed assets")
	}
	offer.Downloadable = true
	if _, err := r.beginDownload(t.Context(), "1.2.4"); err == nil {
		t.Fatal("accepted a different version")
	}
	ctx, err := r.beginDownload(t.Context(), offer.Version)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.beginDownload(t.Context(), offer.Version); err == nil {
		t.Fatal("started a second download")
	}
	r.download.stop(offer.Version)
	r.download.finish(ctx, ctx.Err())
	if r.download.snapshot().Phase != updateCancelled {
		t.Fatal("lost cancellation")
	}
}

func TestLatestRelease(t *testing.T) {
	for _, tc := range []struct {
		name, tag, page, skipped string
		draft, prerelease, want  bool
		status                   int
	}{
		{name: "numeric", tag: "v1.10.0", want: true},
		{name: "older", tag: "v1.1.0"},
		{name: "same", tag: "v1.2.0"},
		{name: "skipped", tag: "v1.10.0", skipped: "1.10.0"},
		{name: "below skipped", tag: "v1.3.0", skipped: "1.10.0"},
		{name: "above skipped", tag: "v1.11.0", skipped: "1.10.0", want: true},
		{name: "draft", tag: "v1.3.0", draft: true},
		{name: "prerelease", tag: "v1.3.0", prerelease: true},
		{name: "prerelease tag", tag: "v1.3.0-rc"},
		{name: "invalid URL", tag: "v1.3.0", page: "https://github.com/other/project/releases/tag/v1.3.0"},
		{name: "HTTP URL", tag: "v1.3.0", page: "http://github.com/SlamperBOOM/SplitWay/releases/tag/v1.3.0"},
		{name: "unavailable", status: 503},
		{name: "missing", status: 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.status != 0 {
					w.WriteHeader(tc.status)
					return
				}
				page := tc.page
				if page == "" {
					page = "https://github.com/SlamperBOOM/SplitWay/releases/tag/" + tc.tag
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": tc.tag, "html_url": page, "draft": tc.draft, "prerelease": tc.prerelease})
			}))
			defer srv.Close()
			offer, _ := newUpdateSource(srv.URL, "").latestRelease(t.Context(), "1.2.0-dev", tc.skipped)
			if (offer != nil) != tc.want {
				t.Fatalf("offer = %+v, want available %v", offer, tc.want)
			}
		})
	}
}

func TestReleaseSchedule(t *testing.T) {
	// Persist real settings and rebuild releaseState between triggers.
	dir := t.TempDir()
	repo := &store.SettingsRepo{Store: store.New(dir)}
	at := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	now := at
	clock := func() time.Time { return now }
	save := func(set store.Settings) (store.Settings, error) {
		return repo.Update(func(s *store.Settings) error { *s = set; return nil })
	}
	enable := func(on string) {
		if _, err := repo.Update(func(s *store.Settings) error { s.UpdateCheck = on; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	s := newUpdateSource(releaseEndpoint, "")
	var calls []string
	s.client.Transport = assetTransport(func(req *http.Request) (*http.Response, error) {
		calls = append(calls, now.Format("15:04"))
		if len(calls) <= 2 {
			return nil, context.DeadlineExceeded
		}
		return releaseReply(200, nil), nil
	})
	var state releaseState
	check := func(offset time.Duration, want int) {
		t.Helper()
		now = at.Add(offset)
		state.check(t.Context(), s, "1.2.0", clock, repo.Get, save)
		if len(calls) != want {
			t.Fatalf("at %v got %v, want %d", now, calls, want)
		}
	}
	check(0, 0)
	enable("on")
	check(0, 1)
	check(14*time.Minute+59*time.Second, 1)
	check(15*time.Minute, 2)
	state = releaseState{}
	repo = &store.SettingsRepo{Store: store.New(dir)}
	check(74*time.Minute, 2)
	check(75*time.Minute, 3)
	check(76*time.Minute, 3)
	before, err := repo.Get()
	if err != nil || before.UpdateFailureCount != 0 || before.LastUpdateSuccess != "2026-12-19T11:15:00Z" || before.AutoDownload {
		t.Fatalf("successful no-update check: %+v, %v", before, err)
	}
	now = at.Add(2 * time.Hour)
	if _, err := state.checkManually(t.Context(), s, "1.2.0"); err != nil {
		t.Fatal(err)
	}
	if after, err := repo.Get(); err != nil || after != before {
		t.Fatalf("manual changed schedule: %+v, %v", after, err)
	}
	check(435*time.Minute-time.Nanosecond, 4)
	check(435*time.Minute, 5)
	t.Logf("automatic and manual requests: %v", calls)
	enable("off")
	check(48*time.Hour, 5)
	enable("on")
	check(48*time.Hour, 6)
	check(48*time.Hour, 6)
	t.Logf("disabled after 17:15, resumed after sleep: %v", calls)
}

func releaseReply(status int, h http.Header) *http.Response {
	const body = `{"tag_name":"v1.2.0","html_url":"https://github.com/SlamperBOOM/SplitWay/releases/tag/v1.2.0","draft":false,"prerelease":false}`
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

func TestReleaseFailureAndLimits(t *testing.T) {
	at := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	now := at
	set := store.Settings{UpdateCheck: "on"}
	source := newUpdateSource(releaseEndpoint, "")
	var state releaseState
	var calls int
	code := 503
	var headers http.Header
	source.client.Transport = assetTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if code == 0 {
			state.stop()
			return nil, context.Canceled
		}
		return releaseReply(code, headers), nil
	})
	check := func(minutes, want, failures int) {
		t.Helper()
		now = at.Add(time.Duration(minutes) * time.Minute)
		state.check(t.Context(), source, "1.2.0", func() time.Time { return now },
			func() (store.Settings, error) { return set, nil }, func(next store.Settings) (store.Settings, error) { set = next; return set, nil })
		if calls != want || set.UpdateFailureCount != failures {
			t.Fatalf("minute %d: calls=%d, settings=%+v", minutes, calls, set)
		}
	}
	check(0, 1, 1)
	set.UpdateCheck = "off"
	check(15, 1, 1)
	set.UpdateCheck = "on"
	check(15, 2, 2)
	check(75, 3, 2)
	check(134, 3, 2)
	code = 429
	headers = http.Header{"Retry-After": {"7200"}}
	check(135, 4, 2)
	state = releaseState{}
	check(254, 4, 2)
	code = 403
	headers = http.Header{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset": {strconv.FormatInt(at.Add(400*time.Minute).Unix(), 10)}}
	check(255, 5, 2)
	check(399, 5, 2)
	code = 200
	check(400, 6, 0)
	if set.UpdateRetryAfter != "" {
		t.Fatal("did not clear server limit")
	}
	code = 0
	check(760, 7, 0)
	check(1119, 7, 0)
	set.LastUpdateSuccess = "" // legacy attempt, no recorded outcome
	check(1119, 7, 0)
	if set.LastUpdateSuccess != "" {
		t.Fatal("legacy attempt promoted to success")
	}
	code = 200
	check(1120, 8, 0)
}

func TestReleaseAttempts(t *testing.T) {
	now := time.Now().UTC()
	set := store.Settings{UpdateCheck: "on"}
	var calls atomic.Int32
	src := newUpdateSource(releaseEndpoint, "")
	src.client.Transport = assetTransport(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		return releaseReply(200, nil), nil
	})
	var state releaseState
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			state.check(t.Context(), src, "1.2.0", func() time.Time { return now }, func() (store.Settings, error) { return set, nil },
				func(next store.Settings) (store.Settings, error) { set = next; return set, nil })
		})
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("duplicate requests: %d", calls.Load())
	}
}

func TestUpdateHTTPBounds(t *testing.T) {
	var reached bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { reached = true }))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, target.URL, http.StatusFound)
			return
		}
		_, _ = w.Write(make([]byte, maxUpdateBytes+1))
	}))
	defer srv.Close()
	source := newUpdateSource(srv.URL, "")
	for _, path := range []string{"/redirect", "/large"} {
		if _, err := source.get(context.Background(), srv.URL+path); err == nil {
			t.Errorf("%s unexpectedly succeeded", path)
		}
	}
	if reached {
		t.Fatal("followed foreign redirect")
	}
}

func TestManualReleaseCheckIncludesSkippedVersion(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v1.3.0", "html_url": releasePage + "v1.3.0", "draft": false, "prerelease": false,
		})
	}))
	defer srv.Close()
	source := newUpdateSource(srv.URL, "")
	var state releaseState
	settings := store.Settings{UpdateCheck: "on", SkippedVersion: "1.3.0"}
	now := time.Now()
	load := func() (store.Settings, error) { return settings, nil }
	stamp := func(next store.Settings) (store.Settings, error) { settings = next; return settings, nil }
	if !state.check(t.Context(), source, "1.2.0", func() time.Time { return now }, load, stamp) || state.offer != nil {
		t.Fatalf("scheduled check must hide skipped release: %+v", state.offer)
	}
	before := settings
	offer, err := state.checkManually(t.Context(), source, "1.2.0")
	if err != nil || offer == nil || offer.Version != "1.3.0" {
		t.Fatalf("manual offer=%+v, err=%v", offer, err)
	}
	if settings != before || state.offer != nil || requests.Load() != 2 {
		t.Fatalf("manual check changed scheduled state: %+v, requests=%d", settings, requests.Load())
	}
	state.request.Lock()
	_, err = state.checkManually(t.Context(), source, "1.2.0")
	state.request.Unlock()
	if err == nil || requests.Load() != 2 {
		t.Fatal("manual check ran alongside an active check")
	}
}

// The response can arrive later than the attempt. A skipped release is still a
// successful check and the interval starts when GitHub answered.
func TestSkippedReleaseCompletionAndManual(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	set := store.Settings{UpdateCheck: "on", SkippedVersion: "1.2.0", UpdateFailureCount: 1}
	var state releaseState
	source := newUpdateSource(releaseEndpoint, "")
	calls := 0
	source.client.Transport = assetTransport(func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			if set.LastUpdateCheck != "2026-12-19T10:00:00Z" {
				t.Fatal("attempt was not saved before request")
			}
			if _, err := state.checkManually(t.Context(), source, "1.1.0"); err != errCheckBusy {
				t.Fatalf("concurrent manual check: %v", err)
			}
			now = now.Add(7 * time.Second)
		}
		return releaseReply(200, nil), nil
	})
	check := func() bool {
		return state.check(t.Context(), source, "1.1.0", func() time.Time { return now },
			func() (store.Settings, error) { return set, nil },
			func(next store.Settings) (store.Settings, error) { set = next; return set, nil })
	}
	if !check() || state.offer != nil || set.UpdateFailureCount != 0 || set.LastUpdateSuccess != "2026-12-19T10:00:07Z" {
		t.Fatalf("unexpected schedule for skipped version: %+v", set)
	}
	set.UpdateCheck = "off"
	before := set
	offer, err := state.checkManually(t.Context(), source, "1.1.0")
	if err != nil || offer == nil || set != before || state.offer != nil || calls != 2 {
		t.Fatalf("manual check with automatic checks off: %+v, %v", offer, err)
	}
	set.UpdateCheck = "on"
	now = now.Add(6*time.Hour - time.Second)
	if check() || calls != 2 {
		t.Fatal("interval measured from attempt instead of response")
	}
	now = now.Add(time.Second)
	if !check() || calls != 3 {
		t.Fatal("no check at 6 hours after success")
	}
}
