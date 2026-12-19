package main

import (
	"testing"

	"github.com/wailsapp/wails/v3/pkg/services/notifications"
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
