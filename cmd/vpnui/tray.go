package main

import (
	"context"
	"embed"
	"encoding/json"

	"github.com/wailsapp/wails/v3/pkg/application"

	"customvpnclient/internal/session"
)

// The tray icons are made by tools/mkicon from its SVGs; the app icon is in rsrc_windows_amd64.syso.
//
//go:embed icons/tray-*.ico
var trayIcons embed.FS

var trayLabels = map[session.State]string{
	session.Disconnected: "Disconnected",
	session.Connecting:   "Connecting…",
	session.Connected:    "Connected",
	session.Reconnecting: "Reconnecting…",
	session.Failed:       "Connection failed",
}

// traySignal is what the tray should show next: the service's link is down, a session.state
// event, or (both empty) ask the service for the current state.
type traySignal struct {
	down bool
	ev   *session.StateEvent
}

// setTray queues a signal, replacing one the tray has not taken yet. Only loop() calls it.
func (v *VPN) setTray(s traySignal) {
	if v.trayCh == nil { // no tray before ServiceStartup (tests)
		return
	}
	select {
	case <-v.trayCh:
	default:
	}
	v.trayCh <- s
}

func (v *VPN) trayEvent(name string, data json.RawMessage) {
	if name != "session.state" {
		return
	}
	var ev session.StateEvent
	if json.Unmarshal(data, &ev) == nil {
		v.setTray(traySignal{ev: &ev})
	}
}

// trayLoop owns the tray icon. It runs apart from loop() because looking up the state or the
// kill switch is a service call, and loop() must keep draining the pipe's events meanwhile.
func (v *VPN) trayLoop(ctx context.Context) {
	for {
		var s traySignal
		select {
		case <-ctx.Done():
			return
		case s = <-v.trayCh:
		}
		if s.down {
			v.showTray("down", "service not running")
			continue
		}
		st := s.ev
		if st == nil {
			cur, err := v.Status()
			if err != nil {
				continue
			}
			st = &session.StateEvent{State: cur.State, ProfileID: cur.ProfileID}
		}
		v.showTray(v.trayLook(st), trayLabels[st.State])
	}
}

// trayLook matches the lamp on the Status screen: green connected, yellow on the way, red
// when the kill switch blocks traffic or the connection failed, and "off" for direct.
func (v *VPN) trayLook(st *session.StateEvent) string {
	switch st.State {
	case session.Connected:
		return "go"
	case session.Connecting:
		return "wait"
	case session.Failed:
		return "blocked"
	case session.Reconnecting:
		if ps, err := v.ListProfiles(); err == nil {
			for _, p := range ps {
				if p.ID == st.ProfileID && p.KillSwitch {
					return "blocked"
				}
			}
		}
		return "wait"
	}
	return "off"
}

func (v *VPN) showTray(look, label string) {
	icon, err := trayIcons.ReadFile("icons/tray-" + look + ".ico")
	if err != nil || v.tray == nil {
		return
	}
	v.tray.SetIcon(icon).SetDarkModeIcon(icon)
	v.tray.SetTooltip("CustomVPNClient: " + label)
}

// newTray makes the tray icon in its "off" look until the service reports a state.
func newTray(app *application.App) *application.SystemTray {
	icon, _ := trayIcons.ReadFile("icons/tray-off.ico")
	tray := app.SystemTray.New().SetIcon(icon).SetDarkModeIcon(icon)
	tray.SetTooltip("CustomVPNClient")
	return tray
}
