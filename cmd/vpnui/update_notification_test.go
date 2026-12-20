package main

import (
	"testing"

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
	if got := state.takeActivation(); got == nil || got.Version != "1.0.0" || got.URL != releasePage+"v1.0.0" {
		t.Fatalf("activation=%+v", got)
	}
	if state.takeActivation() != nil {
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
