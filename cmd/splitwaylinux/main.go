//go:build linux && !android

package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"

	"github.com/wailsapp/wails/v3/pkg/application"

	"splitway/frontend"
	"splitway/internal/platform/linux"
)

func dialService(ctx context.Context) (net.Conn, error) {
	d := net.Dialer{Timeout: linux.Handshake}
	c, err := d.DialContext(ctx, "unix", linux.Socket)
	if err != nil {
		return nil, err
	}
	if err = linux.CheckPeer(c.(*net.UnixConn), true); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func main() {
	if os.Geteuid() == 0 {
		log.Fatal("Run SplitWay from your desktop session without sudo")
	}
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(clientVersion)
		return
	}
	setDesktopIdentity()
	if len(os.Args) == 2 && os.Args[1] == "--display-qr" {
		if displayQR() != nil {
			os.Exit(1)
		}
		return
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		log.Fatal("Cannot locate desktop configuration directory")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var window *application.WebviewWindow
	vpn := &VPN{relayLookup: net.DefaultResolver.LookupNetIP, lookupConnected: linux.LookupConnected, releaseWake: make(chan struct{}, 1), lib: newLibrary(filepath.Join(dir, "splitway")), dial: dialService, ctx: ctx, status: idle()}
	app := application.New(application.Options{
		Name: desktopName, Description: "VPN client with split tunneling",
		Linux:  application.LinuxOptions{ApplicationID: desktopID, ProgramName: desktopID},
		Assets: application.AssetOptions{Handler: application.AssetFileServerFS(frontend.Assets())},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.splitway.ui",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if window != nil {
					window.Show().Focus()
				}
			},
		},
		Services:   []application.Service{application.NewService(vpn)},
		OnShutdown: cancel,
	})
	vpn.desktop = nativeFiles(app)
	vpn.emit = func(event string, data any) {
		if ctx.Err() == nil {
			app.Event.Emit(event, data)
		}
	}
	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Hidden: slices.Contains(os.Args[1:], "--autostart"), Title: desktopName, Width: 960, Height: 720, MinWidth: 720, MinHeight: 600, URL: "/?platform=linux",
	})
	vpn.setupTray(app, window)
	go vpn.monitor()
	go vpn.maintainSubscriptions()
	go vpn.maintainReleases()
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
