package main

import (
	"embed"
	"slices"

	"github.com/wailsapp/wails/v3/pkg/application"

	"splitway/internal/ipc"
	"splitway/internal/session"
)

// The tray icons are made by tools/mkicon from its SVGs; the app icon is in rsrc_windows_amd64.syso.
//
//go:embed icons/tray-*.ico
var trayIcons embed.FS

// Tray item actions; main.go maps them to VPN calls.
const (
	ActConnect         = "connect" // Arg: profile id
	ActDisconnect      = "disconnect"
	ActCancelReconnect = "cancelReconnect"
	ActStartService    = "startService"
	ActUpdate          = "update"
	ActOpen            = "open"
	ActQuit            = "quit"
)

// TrayItem is one menu entry: a separator, a submenu (Sub), or an item with an action.
type TrayItem struct {
	Label                        string
	Action, Arg                  string
	Disabled, Checked, Separator bool
	Sub                          []TrayItem
}

// TrayModel is everything the tray shows (US1): the icon look (icons/tray-<Look>.ico), the
// tooltip and the menu.
type TrayModel struct {
	Look    string
	Tooltip string
	Items   []TrayItem
}

var separator = TrayItem{Separator: true}

// trayModel decides the tray from the cached service view. Pure, so every state is tested.
func trayModel(link Link, st session.Status, profiles []ipc.ProfileInfo, lastProfileID, lang string) TrayModel {
	tail := []TrayItem{{Label: tr(lang, "tray.open"), Action: ActOpen}, {Label: tr(lang, "tray.quit"), Action: ActQuit}}
	if link.Starting && !link.Up {
		s := tr(lang, "tray.starting")
		return TrayModel{Look: "down", Tooltip: s, Items: append([]TrayItem{{Label: s, Disabled: true}, separator}, tail...)}
	}
	if !link.Up {
		down := tr(lang, "tray.serviceDown")
		return TrayModel{Look: "down", Tooltip: down, Items: append([]TrayItem{
			{Label: down, Disabled: true}, {Label: tr(lang, "tray.startService"), Action: ActStartService}, separator,
		}, tail...)}
	}
	name := func(id string) string {
		for _, p := range profiles {
			if p.ID == id {
				return p.Name
			}
		}
		return ""
	}
	state := tr(lang, "state."+string(st.State))
	if state == "" {
		state = tr(lang, "state.Disconnected")
	}
	if n := name(st.ProfileID); n != "" && st.State != session.Disconnected && st.State != "" {
		state += " - " + n
	}
	m := TrayModel{Look: trayLook(st, profiles), Tooltip: state, Items: []TrayItem{{Label: state, Disabled: true}}}

	running := st.State == session.Connecting || st.State == session.Connected || st.State == session.Reconnecting
	current := lastProfileID
	switch {
	case running:
		current = st.ProfileID
		m.Items = append(m.Items, TrayItem{Label: tr(lang, "tray.disconnect"), Action: ActDisconnect})
		if st.State == session.Reconnecting {
			m.Items = append(m.Items, TrayItem{Label: tr(lang, "tray.cancelReconnect"), Action: ActCancelReconnect})
		}
	case name(lastProfileID) != "":
		m.Items = append(m.Items, TrayItem{Label: tr(lang, "tray.connect", name(lastProfileID)), Action: ActConnect, Arg: lastProfileID})
	}
	var sub []TrayItem
	for _, p := range profiles {
		sub = append(sub, TrayItem{Label: p.Name, Action: ActConnect, Arg: p.ID, Checked: p.ID == current})
	}
	m.Items = append(m.Items, separator, TrayItem{Label: tr(lang, "tray.profiles"), Sub: sub, Disabled: len(sub) == 0}, separator)
	m.Items = append(m.Items, tail...)
	return m
}

// trayLook matches the lamp on the Status screen: green connected, yellow on the way, red
// when the kill switch blocks traffic or the connection failed, and "off" for direct.
func trayLook(st session.Status, profiles []ipc.ProfileInfo) string {
	switch st.State {
	case session.Connected:
		return "go"
	case session.Connecting:
		return "wait"
	case session.Failed:
		return "blocked"
	case session.Reconnecting:
		if killSwitch(profiles, st.ProfileID) {
			return "blocked"
		}
		return "wait"
	}
	return "off"
}

func killSwitch(profiles []ipc.ProfileInfo, id string) bool {
	for _, p := range profiles {
		if p.ID == id {
			return p.KillSwitch
		}
	}
	return false
}

// renderTray shows m: icon, tooltip and a rebuilt menu whose items call do.
func renderTray(tray *application.SystemTray, menu *application.Menu, m TrayModel, do func(TrayItem)) {
	if icon, err := trayIcons.ReadFile("icons/tray-" + m.Look + ".ico"); err == nil {
		tray.SetIcon(icon).SetDarkModeIcon(icon)
	}
	tray.SetTooltip("Splitway: " + m.Tooltip)
	menu.Clear()
	addTrayItems(menu, m.Items, false, do)
	menu.Update()
}

func addTrayItems(menu *application.Menu, items []TrayItem, checkable bool, do func(TrayItem)) {
	for _, it := range items {
		switch {
		case it.Separator:
			menu.AddSeparator()
		case len(it.Sub) > 0:
			addTrayItems(menu.AddSubmenu(it.Label), it.Sub, true, do)
		default:
			var mi *application.MenuItem
			if checkable {
				mi = menu.AddCheckbox(it.Label, it.Checked)
			} else {
				mi = menu.Add(it.Label)
			}
			mi.SetEnabled(!it.Disabled)
			if it.Action != "" {
				mi.OnClick(func(*application.Context) { go do(it) }) // VPN calls must not hold the UI thread
			}
		}
	}
}

func (v *VPN) trayForSnapshot(s Snapshot) TrayModel {
	model := trayModel(s.Link, s.Status, s.Profiles, s.Settings.LastProfileID, uiLang(s.Settings.Language))
	// "Later" dismisses the banner only. All menu variants end with Open and Quit.
	v.release.mu.Lock()
	offer := v.release.offer
	v.release.mu.Unlock()
	if offer != nil {
		item := TrayItem{Label: tr(uiLang(s.Settings.Language), "tray.update"), Action: ActUpdate, Arg: offer.Version}
		model.Items = slices.Insert(model.Items, len(model.Items)-2, item)
	}
	if s.Operation.Kind != "" {
		for i, item := range model.Items {
			if item.Action == ActConnect || len(item.Sub) > 0 || (s.Operation.Kind != "connect" && (item.Action == ActDisconnect || item.Action == ActCancelReconnect)) {
				model.Items[i].Disabled = true
			}
		}
	}
	return model
}
