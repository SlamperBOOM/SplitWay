//go:build linux && !android

package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/godbus/dbus/v5"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"slices"
	"time"

	"splitway/cmd/vpnui/icons"
	"splitway/internal/store"
)

// GNOME can own the notification bus name before its first reply is
// ready. Allow cold activation, but never send a second Notify on timeout.
// The display duration in each request is independent of this deadline.
const noticeReplyTimeout = 12 * time.Second

func notificationHints() map[string]dbus.Variant {
	// The Freedesktop notification spec requires the ID without ".desktop".
	return map[string]dbus.Variant{"desktop-entry": dbus.MakeVariant(desktopID)}
}

func desktopNotice(title, text string) error {
	bus, err := dbus.SessionBus()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), noticeReplyTimeout)
	defer cancel()
	var id uint32
	err = bus.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications").CallWithContext(ctx, "org.freedesktop.Notifications.Notify", 0, desktopName, uint32(0), desktopID, title, text, []string{}, notificationHints(), int32(5000)).Store(&id)
	if err == nil && id == 0 {
		return errors.New("notification rejected")
	}
	return err
}

// Subscribe on a private connection before Notify so even a fast click is
// delivered. The notification selects an offer. It cannot authorize installation.
func updateNotice(parent context.Context, text string, clicked func()) error {
	bus, err := dbus.ConnectSessionBus()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, noticeReplyTimeout)
	defer cancel()
	const service = "org.freedesktop.Notifications"
	const path = "/org/freedesktop/Notifications"
	if err = bus.AddMatchSignalContext(ctx, dbus.WithMatchSender(service), dbus.WithMatchObjectPath(path), dbus.WithMatchInterface(service)); err != nil {
		_ = bus.Close()
		return err
	}
	events := make(chan *dbus.Signal, 8)
	bus.Signal(events)
	var id uint32
	err = bus.Object(service, path).CallWithContext(ctx, service+".Notify", 0, desktopName, uint32(0), desktopID, desktopName, text, []string{"default", desktopName}, notificationHints(), int32(12000)).Store(&id)
	if err != nil || id == 0 {
		_ = bus.Close()
		return errors.New("notification rejected")
	}
	go func() {
		defer bus.Close()
		expiry := time.NewTimer(30 * time.Minute)
		defer expiry.Stop()
		for {
			select {
			case <-parent.Done():
				return
			case <-expiry.C:
				return
			case e, ok := <-events:
				if !ok {
					return
				}
				if e == nil || len(e.Body) != 2 || e.Body[0] != id {
					continue
				}
				if e.Name == service+".NotificationClosed" {
					return
				}
				if e.Name == service+".ActionInvoked" && e.Body[1] == "default" {
					clicked()
					return
				}
			}
		}
	}()
	return nil
}

func (v *VPN) setupTray(app *application.App, w *application.WebviewWindow) {
	tray := app.SystemTray.New()
	menu := app.NewMenu()
	tray.SetIcon(icons.PNG("off")).SetMenu(menu)
	open := func() {
		if w.IsMinimised() {
			w.UnMinimise()
		}
		w.Show().Focus()
	}
	tray.OnClick(open)
	v.desktop.active = func() bool { return w.IsVisible() && w.IsFocused() }
	v.desktop.releaseNotice = func(text string, clicked func()) error {
		return updateNotice(v.context(), text, func() { open(); clicked() })
	}
	v.refreshTray = make(chan struct{}, 1)
	w.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) { w.Hide(); e.Cancel() })
	quit := func() error {
		set, _ := v.GetSettings()
		if set.KeepRunning && v.editingBlocked() {
			w.Hide()
			return nil
		}
		if e := v.disconnectAndWait(); e != nil {
			return e
		}
		app.Quit()
		return nil
	}
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go func() {
			settings, _ := v.GetSettings()
			if settings.ConnectOnStart && settings.LastProfileID != "" && v.Link().Up {
				if profiles, e := v.ListProfiles(); e == nil {
					for _, p := range profiles {
						if p.ID == settings.LastProfileID {
							_ = v.Connect(p.ID)
							break
						}
					}
				}
			}
			v.changed()
			// The desktop menu stores numeric item IDs. Rebuilding an identical
			// layout can invalidate a click already in flight over D-Bus.
			var lastState, lastLang, lastID string
			var lastLink Link
			var lastProfiles []Profile
			for {
				select {
				case <-v.context().Done():
					return
				case <-v.refreshTray:
				}
				st, l := v.Status(), v.Link()
				settings, _ = v.GetSettings()
				ps, _ := v.ListProfiles()
				lang := language(settings)
				if lastState == st.State && lastLang == lang && lastID == st.ProfileID && lastLink == l && slices.EqualFunc(lastProfiles, ps, func(a, b Profile) bool { return a.ID == b.ID && a.Name == b.Name }) {
					continue
				}
				lastState, lastLang, lastID, lastLink, lastProfiles = st.State, lang, st.ProfileID, l, ps
				t := func(en, ru string) string {
					if lang == "ru" {
						return ru
					}
					return en
				}
				state := map[string]string{"Disconnected": t("Disconnected", "Отключено"), "Connecting": t("Connecting", "Подключение"), "Connected": t("Connected", "Подключено"), "Reconnecting": t("Reconnecting", "Переподключение"), "Failed": t("Connection failed", "Ошибка подключения")}[st.State]
				look := map[string]string{"Disconnected": "off", "Connecting": "wait", "Connected": "go", "Reconnecting": "wait", "Failed": "blocked"}[st.State]
				if !l.Up {
					look, state = "down", t("Service unavailable", "Служба недоступна")
				} else if l.Blocked {
					look, state = "blocked", t("Internet access blocked", "Интернет заблокирован")
				}
				for _, p := range ps {
					if p.ID == st.ProfileID {
						state += " · " + p.Name
					}
				}
				application.InvokeSync(func() {
					tray.SetIcon(icons.PNG(look))
					tray.SetTooltip("SplitWay · " + state)
					menu.Clear()
					menu.Add(state).SetEnabled(false)
					action := func(item *application.MenuItem, f func() error) {
						item.OnClick(func(*application.Context) {
							go func() {
								if e := f(); e != nil {
									v.logEvent("tray command failed")
									v.notice(store.NotifyError, "Open SplitWay to review the error.", "Откройте SplitWay, чтобы проверить ошибку.")
									open()
								}
								v.changed()
							}()
						})
					}
					if !l.Up && l.Reason != "access" {
						action(menu.Add(t("Start service", "Запустить службу")), v.StartService)
					}
					if l.Up && !l.Blocked {
						switch st.State {
						case "Reconnecting":
							action(menu.Add(t("Cancel reconnect", "Остановить переподключение")), v.CancelReconnect)
						case "Connected", "Connecting":
							action(menu.Add(t("Disconnect", "Отключить")), v.Disconnect)
						}
						if len(ps) > 0 && st.State != "Connecting" && st.State != "Reconnecting" {
							sub := menu.AddSubmenu(t("Profiles", "Профили"))
							for _, p := range ps {
								item := sub.AddCheckbox(p.Name, st.ProfileID == p.ID)
								item.SetEnabled(p.ID != st.ProfileID)
								action(item, func() error { return v.Connect(p.ID) })
							}
						}
					}
					menu.AddSeparator()
					menu.Add(t("Open SplitWay", "Открыть SplitWay")).OnClick(func(*application.Context) { open() })
					action(menu.Add(t("Quit", "Выйти")), quit)
					menu.Update()
					tray.SetMenu(menu)
				})
			}
		}()
	})
}

func (v *VPN) OpenRepository() error {
	if v.desktop.openURL == nil {
		return fmt.Errorf("desktop browser unavailable")
	}
	return v.desktop.openURL(repositoryURL)
}
