package main

import (
	"slices"
	"testing"

	"customvpnclient/internal/ipc"
	"customvpnclient/internal/profile"
	"customvpnclient/internal/session"
)

var trayProfiles = []ipc.ProfileInfo{
	{Profile: profile.Profile{ID: "p1", Name: "Home", KillSwitch: true}},
	{Profile: profile.Profile{ID: "p2", Name: "Office"}},
}

// labels lists the top-level items as "label" or "label (off)" for a disabled one.
func labels(m TrayModel) []string {
	var out []string
	for _, it := range m.Items {
		l := it.Label
		if it.Separator {
			l = "-"
		}
		if it.Disabled {
			l += " (off)"
		}
		out = append(out, l)
	}
	return out
}

func TestTrayModel(t *testing.T) {
	up := Link{Up: true}
	for _, c := range []struct {
		name    string
		link    Link
		st      session.Status
		last    string
		look    string
		tooltip string
		items   []string
	}{
		{"disconnected", up, session.Status{State: session.Disconnected}, "p2", "off", "Disconnected",
			[]string{"Disconnected (off)", "Connect Office", "-", "Profiles", "-", "Open", "Quit"}},
		{"disconnected, no last profile", up, session.Status{State: session.Disconnected}, "", "off", "Disconnected",
			[]string{"Disconnected (off)", "-", "Profiles", "-", "Open", "Quit"}},
		{"last profile deleted", up, session.Status{State: session.Disconnected}, "gone", "off", "Disconnected",
			[]string{"Disconnected (off)", "-", "Profiles", "-", "Open", "Quit"}},
		{"connecting", up, session.Status{State: session.Connecting, ProfileID: "p2"}, "p2", "wait", "Connecting… - Office",
			[]string{"Connecting… - Office (off)", "Disconnect", "-", "Profiles", "-", "Open", "Quit"}},
		{"connected", up, session.Status{State: session.Connected, ProfileID: "p2"}, "p2", "go", "Connected - Office",
			[]string{"Connected - Office (off)", "Disconnect", "-", "Profiles", "-", "Open", "Quit"}},
		{"reconnecting with kill switch", up, session.Status{State: session.Reconnecting, ProfileID: "p1"}, "p1", "blocked", "Reconnecting… - Home",
			[]string{"Reconnecting… - Home (off)", "Disconnect", "Cancel reconnect", "-", "Profiles", "-", "Open", "Quit"}},
		{"reconnecting without kill switch", up, session.Status{State: session.Reconnecting, ProfileID: "p2"}, "p2", "wait", "Reconnecting… - Office",
			[]string{"Reconnecting… - Office (off)", "Disconnect", "Cancel reconnect", "-", "Profiles", "-", "Open", "Quit"}},
		{"failed", up, session.Status{State: session.Failed, ProfileID: "p1"}, "p1", "blocked", "Connection failed - Home",
			[]string{"Connection failed - Home (off)", "Connect Home", "-", "Profiles", "-", "Open", "Quit"}},
		{"service down", Link{Reason: "SERVICE_NOT_RUNNING"}, session.Status{State: session.Connected, ProfileID: "p1"}, "p1", "down", "Service not reachable",
			[]string{"Service not reachable (off)", "Start service", "-", "Open", "Quit"}},
		{"service starting", Link{Reason: "SERVICE_NOT_RUNNING", Starting: true}, session.Status{}, "p1", "down", "Starting the VPN service…",
			[]string{"Starting the VPN service… (off)", "-", "Open", "Quit"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := trayModel(c.link, c.st, trayProfiles, c.last, "en")
			if m.Look != c.look || m.Tooltip != c.tooltip {
				t.Errorf("look %q tooltip %q, want %q %q", m.Look, m.Tooltip, c.look, c.tooltip)
			}
			if got := labels(m); !slices.Equal(got, c.items) {
				t.Errorf("items %q\nwant %q", got, c.items)
			}
			if _, err := trayIcons.ReadFile("icons/tray-" + m.Look + ".ico"); err != nil {
				t.Errorf("no icon: %v", err)
			}
		})
	}
}

func TestTrayModelActions(t *testing.T) {
	m := trayModel(Link{Up: true}, session.Status{State: session.Connected, ProfileID: "p2"}, trayProfiles, "p1", "en")
	var profiles TrayItem
	for _, it := range m.Items {
		if it.Label == "Profiles" {
			profiles = it
		}
		if it.Label == "Disconnect" && it.Action != ActDisconnect {
			t.Errorf("Disconnect action %q", it.Action)
		}
	}
	// The submenu connects the chosen profile and checks the one in use (not the last-used one).
	want := []TrayItem{{Label: "Home", Action: ActConnect, Arg: "p1"}, {Label: "Office", Action: ActConnect, Arg: "p2", Checked: true}}
	if !slices.EqualFunc(profiles.Sub, want, func(a, b TrayItem) bool {
		return a.Label == b.Label && a.Action == b.Action && a.Arg == b.Arg && a.Checked == b.Checked
	}) {
		t.Errorf("profiles submenu %+v, want %+v", profiles.Sub, want)
	}
	d := trayModel(Link{Up: true}, session.Status{State: session.Disconnected}, trayProfiles, "p1", "en")
	if it := d.Items[1]; it.Action != ActConnect || it.Arg != "p1" {
		t.Errorf("Connect item %+v", it)
	}
	if sub := d.Items[3].Sub; !sub[0].Checked || sub[1].Checked {
		t.Errorf("disconnected: the last profile should be checked: %+v", sub)
	}
	if empty := trayModel(Link{Up: true}, session.Status{}, nil, "", "en"); empty.Items[2].Label != "Profiles" || !empty.Items[2].Disabled {
		t.Errorf("no profiles: %+v", empty.Items)
	}
}

func TestTrayModelRussian(t *testing.T) {
	m := trayModel(Link{Up: true}, session.Status{State: session.Disconnected}, trayProfiles, "p2", "ru")
	if got := labels(m); !slices.Equal(got, []string{"Отключено (off)", "Подключить Office", "-", "Профили", "-", "Открыть", "Выход"}) {
		t.Errorf("ru items %q", got)
	}
	if d := trayModel(Link{}, session.Status{}, nil, "", "ru"); d.Tooltip != "Служба недоступна" {
		t.Errorf("ru service down tooltip %q", d.Tooltip)
	}
}
