package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"splitway/internal/session"
	"splitway/internal/store"
)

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
	if got := state.takeActivation(syncedSnapshot(session.Disconnected)); got == nil || got.Version != "1.0.0" || got.URL != releasePage+"v1.0.0" {
		t.Fatalf("activation=%+v", got)
	}
	if state.takeActivation(syncedSnapshot(session.Disconnected)) != nil {
		t.Fatal("activation was delivered twice")
	}
}

func TestReleaseNotificationFilter(t *testing.T) {
	offer := offerForVersion("1.0.0", "1.1.0")
	var sent []string
	v := &VPN{snap: syncedSnapshot(session.Disconnected)}
	sender := windowsNotifications{submit: func(n notifications.NotificationOptions) error {
		if n.ID != releaseNotificationID || n.Data["version"] != offer.Version {
			t.Fatalf("unexpected release notification: %+v", n)
		}
		sent = append(sent, n.Title)
		return nil
	}}
	v.notices = notificationCenter{snapshot: v.Snapshot, system: sender.send}
	v.snap.Settings.UpdateCheck = "on"
	v.snap.Settings.SkippedVersion = "1.0.1"
	v.release.offer = offer
	for _, phase := range []string{"", updateReady} {
		v.release.download.progress = UpdateProgress{Version: offer.Version, Phase: phase}
		v.snap.Settings.DisabledNotifications[store.NotifyUpdate] = true
		before := v.Snapshot().Settings
		v.notifyRelease(t.Context())
		if len(sent) != 0 || v.Release() != offer || v.Snapshot().Settings != before {
			t.Fatalf("filter changed offer or settings, or sent a notification for %q: %v", phase, sent)
		}

		// An unrelated filter must not affect updates. A suppressed notice
		// must not mark the offer as delivered, and later ticks deduplicate.
		v.snap.Settings.DisabledNotifications = store.NotificationFilter{store.NotifyConnected: true}
		v.notifyRelease(t.Context())
		v.notifyRelease(t.Context())
		if len(sent) != 1 || v.Release() != offer {
			t.Fatalf("expected one notification for %q and an intact offer, got %v", phase, sent)
		}
		sent = nil
	}
}

func TestReleaseReminders(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	v := &VPN{snap: syncedSnapshot(session.Disconnected)}
	v.snap.Settings.UpdateCheck = "on"
	var sent []notificationKind
	v.notices = notificationCenter{snapshot: v.Snapshot, system: func(n Note) error {
		sent = append(sent, n.kind)
		return nil
	}}
	source := newUpdateSource(releaseEndpoint, "")
	code := http.StatusOK
	source.client.Transport = assetTransport(func(*http.Request) (*http.Response, error) {
		return releaseReply(code, nil), nil
	})
	check := func(after time.Duration, want int) {
		t.Helper()
		now = now.Add(after)
		v.release.check(t.Context(), source, "1.1.0", func() time.Time { return now },
			func() (store.Settings, error) { return v.snap.Settings, nil },
			func(s store.Settings) (store.Settings, error) { v.snap.Settings = s; return s, nil })
		v.notifyRelease(t.Context())
		v.notifyRelease(t.Context()) // reopening the window must not send a second toast
		if len(sent) != want {
			t.Errorf("at %s: got %v, want %d messages", now, sent, want)
		}
	}
	check(0, 1)
	check(6*time.Hour-time.Second, 1)
	check(time.Second, 2) // ignored
	if err := v.DismissRelease("1.2.0", false); err != nil {
		t.Fatal(err)
	}
	if v.release.offer == nil || v.Release() != nil {
		t.Error("Later must hide the banner and keep the tray offer")
	}
	code = http.StatusServiceUnavailable
	check(6*time.Hour, 2)
	code = http.StatusOK
	check(15*time.Minute, 3)
	if v.Release() == nil {
		t.Error("scheduled retry did not restore the banner")
	}
	v.release.download.progress = UpdateProgress{Version: "1.2.0", Phase: updateDownloading}
	check(6*time.Hour, 3)
	v.release.download.progress.Phase = updateReady
	check(time.Minute, 4)
	check(6*time.Hour, 4)
	if len(sent) == 0 || sent[len(sent)-1] != noticeUpdateReady {
		t.Error("missing ready notification")
	}
}

func TestTrayReleaseActions(t *testing.T) {
	v := &VPN{snap: syncedSnapshot(session.Disconnected)}
	v.snap.Settings.Language = "ru"
	v.snap.Settings.UpdateCheck = "on"
	v.release.offer = backgroundOffer()
	version := v.release.offer.Version
	if err := v.DismissRelease(version, false); err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, item := range v.trayForSnapshot(v.Snapshot()).Items {
		if item.Action == ActUpdate && item.Label == "Доступно обновление" && item.Arg == version && !item.Disabled {
			found++
		}
	}
	if found != 1 {
		t.Fatalf("tray offer count after Later: %d", found)
	}
	var calls int
	start := func(got, action string) error {
		calls++
		if got != version || action != actionDownload {
			t.Fatalf("unexpected action %s %s", got, action)
		}
		_, err := v.release.beginDownload(t.Context(), version)
		return err
	}
	click := func(wantDownloadable bool) {
		t.Helper()
		if !v.openTrayRelease(version, start) {
			t.Fatal("tray click ignored")
		}
		offer := v.TakeReleaseActivation()
		if offer == nil || offer.Version != version || offer.Downloadable != wantDownloadable || v.TakeReleaseActivation() != nil {
			t.Fatalf("wrong activation: %+v", offer)
		}
	}
	click(true)
	click(true)
	v.release.download.finish(t.Context(), nil)
	click(true)
	if calls != 1 || v.UpdateProgress().Phase != updateReady {
		t.Fatal("repeated click redownloaded or installed the update")
	}
	v.release.download.progress = UpdateProgress{}
	v.release.offer = &ReleaseOffer{Version: version}
	click(false)
	v.release.offer = nil
	if v.openTrayRelease(version, start) || calls != 1 {
		t.Fatal("stale or unsigned tray item started a download")
	}
}

func TestReleaseSkipAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	repo := &store.SettingsRepo{Store: store.New(dir)}
	at := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	version := "1.2.0"
	source := newUpdateSource(releaseEndpoint, "")
	source.client.Transport = assetTransport(func(*http.Request) (*http.Response, error) {
		body := `{"draft":false,"prerelease":false,"tag_name":"v` + version + `","html_url":"` + releasePage + `v` + version + `"}`
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	save := func(set store.Settings) (store.Settings, error) {
		return repo.Update(func(s *store.Settings) error { *s = set; return nil })
	}
	// A toast left in notification history can arrive before the first settings snapshot.
	if _, err := repo.Update(func(s *store.Settings) error {
		s.UpdateCheck = "on"
		s.SkippedVersion = version
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	repo = &store.SettingsRepo{Store: store.New(dir)}
	v := new(VPN)
	if !v.release.activateVersion(version, "1.0.0") || v.TakeReleaseActivation() != nil {
		t.Fatal("consumed an activation before reading saved preferences")
	}
	v.snap = syncedSnapshot(session.Disconnected)
	var err error
	v.snap.Settings, err = repo.Get()
	if err != nil {
		t.Fatal(err)
	}
	if v.TakeReleaseActivation() != nil || v.release.opened != nil {
		t.Fatal("stale notification reopened the skipped version")
	}
	sent := 0
	v.notices = notificationCenter{snapshot: v.Snapshot, system: func(n Note) error { sent++; return nil }}
	check := func(want bool) {
		t.Helper()
		if !v.release.check(t.Context(), source, "1.0.0", func() time.Time { return at }, repo.Get, save) {
			t.Fatal("scheduled check failed")
		}
		v.notifyRelease(t.Context())
		found := false
		for _, item := range v.trayForSnapshot(v.Snapshot()).Items {
			if item.Action == ActUpdate {
				found = item.Arg == version
			}
		}
		if found != want || (v.Release() != nil) != want || (want && sent != 1) || (!want && sent != 0) {
			t.Fatalf("version=%s tray=%v banner=%v sent=%d", version, found, v.Release(), sent)
		}
	}
	check(false)
	if manual, err := v.release.checkManually(t.Context(), source, "1.0.0"); err != nil || manual == nil ||
		manual.Version != version || v.Release() != nil || sent != 0 {
		t.Fatalf("manual offer=%v err=%v", manual, err)
	}
	at = at.Add(6 * time.Hour)
	version = "1.3.0"
	check(true)
}
