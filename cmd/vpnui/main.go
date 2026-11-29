package main

import (
	"log"
	"os"
	"slices"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/icons"

	"customvpnclient/frontend"
	"customvpnclient/internal/ipc"
)

// trayFlag starts the GUI hidden in the tray; the logon entry passes it (FR-024).
const trayFlag = "--tray"

func main() {
	var window *application.WebviewWindow
	app := application.New(application.Options{
		Name:        "CustomVPNClient",
		Description: "VPN client with split tunneling",
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(frontend.Assets())},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.customvpnclient.ui",
			// Opening the app again (Start menu) shows the window of the running one.
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if window != nil {
					window.Show().Focus()
				}
			},
		},
		Services: []application.Service{application.NewService(&VPN{pipe: ipc.PipeName})},
	})

	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  "CustomVPNClient",
		Width:  960,
		Height: 640,
		Hidden: slices.Contains(os.Args[1:], trayFlag),
	})
	// Closing the window keeps the app in the tray.
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		window.Hide()
		e.Cancel()
	})

	tray := app.SystemTray.New()
	tray.SetIcon(icons.SystrayLight)
	tray.SetDarkModeIcon(icons.SystrayDark)
	tray.SetTooltip("CustomVPNClient")
	menu := app.NewMenu()
	menu.Add("Open").OnClick(func(*application.Context) { window.Show().Focus() })
	menu.AddSeparator()
	menu.Add("Quit").OnClick(func(*application.Context) { app.Quit() })
	tray.SetMenu(menu)
	tray.OnClick(func() { window.Show().Focus() })

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
