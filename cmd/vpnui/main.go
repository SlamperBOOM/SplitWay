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
	"splitway/internal/selfupdate"
)

// trayFlag starts the GUI hidden in the tray; the logon entry passes it (FR-024).
const trayFlag = "--tray"

func main() {
	selfupdate.EnableLog()
	if len(os.Args) > 1 && (os.Args[1] == shareFlag || os.Args[1] == qrFlag || os.Args[1] == backupFlag) {
		os.Exit(runShareHelper(os.Args[1:]))
	}
	var window *application.WebviewWindow
	show := func() {
		if window.IsMinimised() {
			window.UnMinimise()
		}
		window.Show().Focus()
	}
	// Register the notification service before starting the pipe listener and update checks.
	notifier := notifications.New()
	vpn := &VPN{pipe: ipc.PipeName}
	vpn.release.download.receiveResult(os.Args[1:])
	app := application.New(application.Options{
		Name:        "Splitway",
		Description: "VPN client with split tunneling",
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(frontend.Assets())},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.splitway.ui",
			// Opening the app again from Start shows the running instance.
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if window != nil {
					show()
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
	// Read all three native window properties together when the service confirms a transition.
	vpn.windowActive = func() bool {
		return application.InvokeSyncWithResult(func() bool {
			return window.IsVisible() && !window.IsMinimised() && window.IsFocused()
		})
	}
	vpn.notices = notificationCenter{
		snapshot:     vpn.Snapshot,
		windowActive: vpn.windowActive,
		system:       windowsNotifications{blocked: notificationsDisabled, submit: notifier.SendNotification}.send,
		ui:           func(name string, data ...any) { app.Event.Emit(name, data...) },
	}
	// Closing the window keeps the app in the tray.
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		window.Hide()
		e.Cancel()
	})
	open := func() { show(); go vpn.checkRelease(context.Background()) }
	openRelease := func() {
		show()
		vpn.notices.releaseOpened()
	}
	notifier.OnNotificationResponse(func(result notifications.NotificationResult) {
		if !vpn.release.activateNotification(result, clientVersion) {
			return
		}
		go openRelease()
	})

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
		case ActUpdate:
			if vpn.openTrayRelease(it.Arg, vpn.UpdateAction) {
				openRelease()
			}
		case ActOpen:
			open()
		case ActQuit:
			quit(app, vpn)
		}
		if err != nil {
			vpn.notices.trayFailed(it.Label, err)
		}
	}

	tray := app.SystemTray.New()
	menu := app.NewMenu()
	tray.SetMenu(menu)
	tray.OnClick(open)
	draw := func(s Snapshot) {
		renderTray(tray, menu, vpn.trayForSnapshot(s), do)
	}
	// Both the service and the release checker can change the menu.
	// Rebuild it on the UI thread from the latest state.
	vpn.notices.refreshTray = func() {
		application.InvokeAsync(func() { draw(vpn.Snapshot()) })
	}
	draw(Snapshot{Link: Link{Up: true}}) // "Disconnected" until the service answers
	vpn.OnChange(func(prev, next Snapshot) {
		vpn.notices.refreshTray()
		if !prev.synced && next.synced {
			vpn.notices.releaseOpened() // consume a toast clicked during startup
		}
		if prev.Settings.AutoDownload != next.Settings.AutoDownload {
			if !vpn.Snapshot().Settings.AutoDownload {
				vpn.release.mu.Lock()
				vpn.release.disableAutoLocked()
				vpn.release.mu.Unlock()
			} else if prev.Settings.UpdateCheck == next.Settings.UpdateCheck {
				go vpn.prepareRelease(context.Background())
			}
		}
		if prev.Settings.UpdateCheck != next.Settings.UpdateCheck {
			if vpn.Snapshot().Settings.UpdateCheck == "on" {
				go vpn.checkRelease(context.Background())
			} else {
				vpn.release.stop()
				vpn.notices.releaseChanged()
			}
		}
	})
	vpn.OnChange(vpn.notices.sessionChanged)

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

// quit ends the GUI. With "keep the VPN running after Quit" on, the service and its connection
// stay; off, the service is stopped (it disconnects first) and the next GUI start starts it.
func quit(app *application.App, vpn *VPN) {
	vpn.release.download.shutdown()
	vpn.release.stop()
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
