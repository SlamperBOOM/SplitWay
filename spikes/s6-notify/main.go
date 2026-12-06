// Command s6 is spike S-6 (feature 003 T002): does the Wails v3 notifications service show a
// Windows toast for an unpackaged exe (no MSIX identity)? It starts a window-less Wails app,
// sends one toast, waits, and exits. Check with run-s6.ps1, which also reads the toast back from
// the Action Center history and removes the HKCU keys the service registers.
package main

import (
	"fmt"
	"os"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

const appName = "CVPN-S6-Spike"

func main() {
	n := notifications.New()
	app := application.New(application.Options{
		Name:     appName,
		Services: []application.Service{application.NewService(n)},
	})
	go func() {
		time.Sleep(2 * time.Second) // after ServiceStartup has registered the AUMID
		err := n.SendNotification(notifications.NotificationOptions{
			ID:    "s6",
			Title: "Connection lost",
			Body:  "Reconnecting. Traffic is blocked until the VPN is back.",
		})
		fmt.Println("SendNotification:", err)
		time.Sleep(5 * time.Second)
		app.Quit()
	}()
	if err := app.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
