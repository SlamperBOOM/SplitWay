package main

import (
	"context"
	"log"
	"os"
	"slices"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"splitway/frontend"
	"splitway/internal/ipc"
	"splitway/internal/platform/windows"
)

// trayFlag starts the GUI hidden in the tray; the logon entry passes it (FR-024).
const trayFlag = "--tray"

func main() {
	var window *application.WebviewWindow
	// Register the notification service before starting the pipe listener and update checks.
	notifier := notifications.New()
	vpn := &VPN{pipe: ipc.PipeName, submitNotice: notifier.SendNotification}
	app := application.New(application.Options{
		Name:        "Splitway",
		Description: "VPN client with split tunneling",
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(frontend.Assets())},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.splitway.ui",
			// Opening the app again from Start shows the running instance.
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if window != nil {
					window.Show().Focus()
					go vpn.checkRelease(context.Background())
				}
			},
		},
		Services: []application.Service{application.NewService(notifier), application.NewService(vpn)},
		// SC-004: an idle client sends nothing. WebView2 otherwise phones Microsoft by itself
		// (component updates, variations), 003 final lab run 2026-12-08.
		Windows: application.WindowsOptions{AdditionalBrowserArgs: []string{
			"--disable-background-networking", "--disable-component-update", "--disable-domain-reliability", "--no-pings",
		}},
	})

	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  "Splitway",
		Width:  960,
		Height: 720,
		// The track plans need this much room; narrower, Status and Rules would scroll sideways.
		MinWidth:  720,
		MinHeight: 600,
		Hidden:    slices.Contains(os.Args[1:], trayFlag),
	})
	// Closing the window keeps the app in the tray.
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		window.Hide()
		e.Cancel()
	})
	open := func() { window.Show().Focus(); go vpn.checkRelease(context.Background()) }
	notifier.OnNotificationResponse(func(result notifications.NotificationResult) {
		if !vpn.release.activateNotification(result, clientVersion) {
			return
		}
		go func() {
			if window.IsMinimised() {
				window.UnMinimise()
			}
			window.Show().Focus()
			app.Event.Emit("release.opened")
		}()
	})

	note := func(n Note) {
		if !vpn.Snapshot().Settings.MuteNotifications {
			_ = vpn.sendNotification(notifications.NotificationOptions{ID: "cvpn-state", Title: n.Title, Body: n.Body})
		}
	}
	do := func(it TrayItem) {
		var err error
		switch it.Action {
		case ActConnect:
			err = vpn.Connect(it.Arg)
		case ActDisconnect:
			err = vpn.Disconnect()
		case ActCancelReconnect:
			err = vpn.CancelReconnect()
		case ActStartService:
			err = vpn.StartService()
		case ActOpen:
			open()
		case ActQuit:
			quit(app, vpn)
		}
		if err != nil {
			note(Note{Title: tr(uiLang(vpn.Snapshot().Settings.Language), "tray.failed", it.Label), Body: err.Error()})
		}
	}

	tray := app.SystemTray.New()
	menu := app.NewMenu()
	tray.SetMenu(menu)
	tray.OnClick(open)
	draw := func(s Snapshot) {
		renderTray(tray, menu, trayModel(s.Link, s.Status, s.Profiles, s.Settings.LastProfileID, uiLang(s.Settings.Language)), do)
	}
	draw(Snapshot{Link: Link{Up: true}}) // "Disconnected" until the service answers
	vpn.OnChange(func(prev, next Snapshot) {
		draw(next)
		if prev.Settings.UpdateCheck != next.Settings.UpdateCheck {
			if vpn.Snapshot().Settings.UpdateCheck == "on" {
				go vpn.checkRelease(context.Background())
			} else {
				vpn.release.stop()
				app.Event.Emit("release.changed")
			}
		}
		if n, ok := notification(prev.Status, next.Status, killSwitch(next.Profiles, next.Status.ProfileID), next.Settings.MuteNotifications, uiLang(next.Settings.Language)); ok {
			note(n)
		}
		if n, ok := failoverNote(prev.Status, next.Status, next.Profiles, next.Settings.MuteNotifications, uiLang(next.Settings.Language)); ok {
			note(n)
		}
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

// quit ends the GUI. With "keep the VPN running after Quit" on, the service and its connection
// stay; off, the service is stopped (it disconnects first) and the next GUI start starts it.
func quit(app *application.App, vpn *VPN) {
	// Asked now, not taken from the cache: the setting may have changed outside this window (lab
	// run: set over the pipe, Quit then stopped the service the setting said to keep).
	s, err := vpn.GetSettings()
	if err != nil {
		s = vpn.Snapshot().Settings
	}
	if !s.KeepRunning {
		if err := windows.StopFromGUI(); err != nil {
			log.Printf("stop service: %v", err)
			_ = vpn.Disconnect() // no stop right (older install): at least end the session
		}
	}
	app.Quit()
}
