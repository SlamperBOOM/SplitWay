package main

import (
	"log"

	"github.com/wailsapp/wails/v3/pkg/services/notifications"
	"golang.org/x/sys/windows/registry"

	"splitway/internal/ipc"
)

const releaseNotificationID = "cvpn-update"

type windowsNotifications struct {
	blocked func() bool
	submit  func(notifications.NotificationOptions) error
}

func (w windowsNotifications) send(n Note) error {
	if w.blocked != nil && w.blocked() {
		return ipc.Errorf("NOTIFICATIONS_BLOCKED", "Windows notifications are turned off. Check System > Notifications.")
	}
	if w.submit == nil {
		return ipc.Errorf("NOTIFICATION_FAILED", "The notification service is unavailable.")
	}
	options := notifications.NotificationOptions{Title: n.Title, Body: n.Body}
	switch n.kind {
	case noticeSample:
		options.ID = "splitway-sample"
	case noticeUpdateAvailable, noticeUpdateReady:
		options.ID = releaseNotificationID
		options.Data = map[string]any{"version": n.Version}
	default:
		options.ID = "cvpn-state"
	}
	if err := w.submit(options); err != nil {
		// Notification text and error messages can include profile names.
		log.Printf("Windows notification %s failed (%T)", options.ID, err)
		return ipc.Errorf("NOTIFICATION_FAILED", "Could not send the Windows notification.")
	}
	return nil
}

// Report explicit Windows opt-outs without changing them. Missing values use the OS default.
func notificationsDisabled() bool {
	zero := func(path, name string) bool {
		key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
		if err != nil {
			return false
		}
		defer key.Close()
		value, kind, err := key.GetIntegerValue(name)
		return err == nil && kind == registry.DWORD && value == 0
	}
	const base = `Software\Microsoft\Windows\CurrentVersion\`
	return zero(base+`PushNotifications`, "ToastEnabled") ||
		zero(base+`Notifications\Settings\Splitway`, "Enabled")
}

func (r *releaseState) activateNotification(result notifications.NotificationResult, current string) bool {
	if result.Error != nil || result.Response.ID != releaseNotificationID {
		return false
	}
	version, ok := result.Response.UserInfo["version"].(string)
	return ok && r.activateVersion(version, current)
}
