package main

import "customvpnclient/internal/session"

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
