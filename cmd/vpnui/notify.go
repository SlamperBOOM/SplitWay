package main

import (
	"log"

	"github.com/wailsapp/wails/v3/pkg/services/notifications"
	"golang.org/x/sys/windows/registry"

	"splitway/internal/ipc"
	"splitway/internal/session"
)

// Note is one Windows notification.
type Note struct {
	Title, Body string
}

// notification decides whether a state change is worth a notification (US1): only the changes
// the user did not cause. Connecting, connecting again after a lost connection (every retry),
// and a disconnect the user asked for stay quiet. Pure.
func notification(prev, next session.Status, killSwitch, muted bool, lang string) (Note, bool) {
	if muted || prev.State == next.State || prev.State == "" { // "": the GUI just started
		return Note{}, false
	}
	switch {
	case prev.State == session.Connected && next.State == session.Reconnecting:
		body := tr(lang, "note.reconnecting")
		if killSwitch {
			body += tr(lang, "note.blocked")
		}
		return Note{Title: tr(lang, "note.lost"), Body: body}, true
	case prev.State == session.Reconnecting && next.State == session.Connected:
		return Note{Title: tr(lang, "note.restored"), Body: tr(lang, "note.restoredBody")}, true
	case next.State == session.Failed:
		body := tr(lang, "note.failedDefault")
		if e := next.LastError; e != nil && e.Message != "" {
			body = errText(lang, e.Code, e.Message)
		}
		return Note{Title: tr(lang, "note.failed"), Body: body}, true
	}
	return Note{}, false
}

// failoverNote announces a switch to the backup profile (003 US8, FR-018): the service changes
// the profile of a reconnecting session only when it fails over. Pure.
func failoverNote(prev, next session.Status, profiles []ipc.ProfileInfo, muted bool, lang string) (Note, bool) {
	if muted || prev.State != session.Reconnecting || next.State != session.Reconnecting ||
		prev.ProfileID == "" || next.ProfileID == "" || prev.ProfileID == next.ProfileID {
		return Note{}, false
	}
	name := func(id string) string {
		for _, p := range profiles {
			if p.ID == id {
				return p.Name
			}
		}
		return id
	}
	return Note{Title: tr(lang, "note.failover"), Body: tr(lang, "note.failoverBody", name(prev.ProfileID), name(next.ProfileID))}, true
}

// sendNotification is shared by session changes, release offers and the Settings check.
// Never log the body or payload: a session notification can include profile names.
func (v *VPN) sendNotification(options notifications.NotificationOptions) error {
	if notificationsDisabled() {
		return ipc.Errorf("NOTIFICATIONS_BLOCKED", "Windows notifications are turned off. Check System > Notifications.")
	}
	if v.submitNotice == nil {
		return ipc.Errorf("NOTIFICATION_FAILED", "The notification service is unavailable.")
	}
	if err := v.submitNotice(options); err != nil {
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

// SendSampleNotification lets a user check Windows delivery without interrupting the VPN
// or contacting GitHub. Success means submission only: Windows may silence banners.
func (v *VPN) SendSampleNotification() error {
	set, err := v.GetSettings()
	if err != nil {
		return err
	}
	if set.MuteNotifications {
		return ipc.Errorf("NOTIFICATIONS_MUTED", "Turn on notifications in SplitWay first.")
	}
	lang := uiLang(set.Language)
	return v.sendNotification(notifications.NotificationOptions{
		ID: "splitway-sample", Title: tr(lang, "note.sample"), Body: tr(lang, "note.sampleBody"),
	})
}
