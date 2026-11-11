package main

import (
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/icons"

	"customvpnclient/frontend"
	"customvpnclient/internal/ipc"
)

func main() {
	app := application.New(application.Options{
		Name:        "CustomVPNClient",
		Description: "VPN client with split tunneling",
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(frontend.Assets())},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.customvpnclient.ui",
		},
		Services: []application.Service{application.NewService(&VPN{pipe: ipc.PipeName})},
	})

	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  "CustomVPNClient",
		Width:  960,
		Height: 640,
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
