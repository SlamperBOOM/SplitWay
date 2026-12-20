package main

import (
	"splitway/internal/ipc"
	"splitway/internal/session"
)

// Note is a localized message, independent of the delivery API.
type Note struct {
	kind                 notificationKind
	Title, Body, Version string
}

// Link.Up can precede the first status and settings from a new pipe.
func readyForConnectionNote(prev, next Snapshot) bool {
	return prev.Link.Up && next.Link.Up && prev.synced && next.synced &&
		prev.Status.State != "" && next.Status.State != "" && prev.Status.State != next.Status.State
}

// Classify the transition before applying preferences or looking up any text.
// A fast connection can skip Connecting. A recovery is a distinct event.
func sessionNotification(prev, next Snapshot) (notificationEvent, bool) {
	from, to := prev.Status.State, next.Status.State
	switch {
	case from == "":
		return notificationEvent{}, false
	case from == to:
		if from != session.Reconnecting || prev.Status.ProfileID == "" || next.Status.ProfileID == "" ||
			prev.Status.ProfileID == next.Status.ProfileID {
			return notificationEvent{}, false
		}
		return notificationEvent{
			kind: noticeFailover,
			from: notificationProfileName(next.Profiles, prev.Status.ProfileID),
			to:   notificationProfileName(next.Profiles, next.Status.ProfileID),
		}, true
	case from == session.Connected && to == session.Reconnecting:
		return notificationEvent{kind: noticeLost, blocked: killSwitch(next.Profiles, next.Status.ProfileID)}, true
	case from == session.Reconnecting && to == session.Connected:
		return notificationEvent{kind: noticeRestored}, true
	case to == session.Failed:
		event := notificationEvent{kind: noticeFailed}
		if e := next.Status.LastError; e != nil {
			event.code, event.message = e.Code, e.Message
		}
		return event, true
	case !readyForConnectionNote(prev, next):
		return notificationEvent{}, false
	case (from == session.Connecting || from == session.Disconnected) && to == session.Connected:
		return notificationEvent{kind: noticeConnected}, true
	case from == session.Connected && to == session.Disconnected:
		return notificationEvent{kind: noticeDisconnected}, true
	}
	return notificationEvent{}, false
}

func notificationProfileName(profiles []ipc.ProfileInfo, id string) string {
	for _, p := range profiles {
		if p.ID == id {
			return p.Name
		}
	}
	return id
}

func (e notificationEvent) render(lang string) Note {
	n := Note{kind: e.kind}
	switch e.kind {
	case noticeConnected:
		n.Title, n.Body = tr(lang, "note.connected"), tr(lang, "note.connectedBody")
	case noticeDisconnected:
		n.Title, n.Body = tr(lang, "note.disconnected"), tr(lang, "note.disconnectedBody")
	case noticeLost:
		n.Title, n.Body = tr(lang, "note.lost"), tr(lang, "note.reconnecting")
		if e.blocked {
			n.Body += tr(lang, "note.blocked")
		}
	case noticeRestored:
		n.Title, n.Body = tr(lang, "note.restored"), tr(lang, "note.restoredBody")
	case noticeFailed:
		n.Title, n.Body = tr(lang, "note.failed"), tr(lang, "note.failedDefault")
		if e.message != "" {
			n.Body = errText(lang, e.code, e.message)
		}
	case noticeFailover:
		n.Title, n.Body = tr(lang, "note.failover"), tr(lang, "note.failoverBody", e.from, e.to)
	case noticeTrayFailed:
		n.Title, n.Body = tr(lang, "tray.failed", e.action), e.message
	case noticeUpdateAvailable:
		n.Title, n.Version = tr(lang, "update.available", e.version), e.version
	case noticeUpdateReady:
		n.Title, n.Version = tr(lang, "update.ready", e.version), e.version
	case noticeSample:
		n.Title, n.Body = tr(lang, "note.sample"), tr(lang, "note.sampleBody")
	}
	return n
}

// SendSampleNotification lets a user check Windows delivery without interrupting the VPN
// or contacting GitHub. Success means submission only: Windows may silence banners.
func (v *VPN) SendSampleNotification() error {
	set, err := v.GetSettings()
	if err != nil {
		return err
	}
	return v.notices.sample(set)
}
