package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/services/notifications"
	"splitway/internal/store"
)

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

func TestReleaseAttempts(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	source := newUpdateSource(srv.URL, "")
	var state releaseState
	settings := store.Settings{UpdateCheck: "off"}
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	load := func() (store.Settings, error) { return settings, nil }
	stamp := func(at string) (store.Settings, error) { settings.LastUpdateCheck = at; return settings, nil }
	check := func(s *releaseState) { s.check(t.Context(), source, "1.2.0", now, load, stamp) }
	check(&state)
	if requests.Load() != 0 {
		t.Fatal("requested without consent")
	}
	settings.UpdateCheck = "on"
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { check(&state) })
	}
	wg.Wait()
	var restarted releaseState
	now = now.Add(23 * time.Hour)
	check(&restarted)
	if requests.Load() != 1 {
		t.Fatalf("requests within 24h = %d", requests.Load())
	}
	now = now.Add(time.Hour)
	check(&restarted)
	if requests.Load() != 2 {
		t.Fatalf("requests after interval = %d", requests.Load())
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
	stamp := func(at string) (store.Settings, error) { settings.LastUpdateCheck = at; return settings, nil }
	if !state.check(t.Context(), source, "1.2.0", now, load, stamp) || state.offer != nil {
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

func TestReleaseNotificationActivation(t *testing.T) {
	var state releaseState
	response := notifications.NotificationResult{Response: notifications.NotificationResponse{
		ID: "cvpn-state", UserInfo: map[string]any{"version": "1.0.0"},
	}}
	if state.activateNotification(response, "0.9.9") {
		t.Fatal("connection notification opened release dialog")
	}
	response.Response.ID = releaseNotificationID
	for _, version := range []string{"0.9.9", "https://example.test/", "v1.0.0"} {
		response.Response.UserInfo["version"] = version
		if state.activateNotification(response, "0.9.9") {
			t.Fatalf("accepted version %q", version)
		}
	}
	response.Response.UserInfo["version"] = "1.0.0"
	response.Response.UserInfo["url"] = "https://example.test/"
	if !state.activateNotification(response, "0.9.9") {
		t.Fatal("click did not make a release available")
	}
	if got := state.takeActivation(); got == nil || got.Version != "1.0.0" || got.URL != releasePage+"v1.0.0" {
		t.Fatalf("activation=%+v", got)
	}
	if state.takeActivation() != nil {
		t.Fatal("activation was delivered twice")
	}
}
