package main

import (
	"log"
	"os"
	"slices"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"customvpnclient/frontend"
	"customvpnclient/internal/ipc"
)

// trayFlag starts the GUI hidden in the tray; the logon entry passes it (FR-024).
const trayFlag = "--tray"

func main() {
	var window *application.WebviewWindow
	vpn := &VPN{pipe: ipc.PipeName}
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
		Services: []application.Service{application.NewService(vpn)},
	})

	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  "CustomVPNClient",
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

	tray := newTray(app)
	vpn.tray = tray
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
