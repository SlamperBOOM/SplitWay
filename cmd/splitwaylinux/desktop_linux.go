//go:build linux && !android

package main

import (
	"context"
	"errors"
	"strings"

	"os/exec"
	"time"

	"github.com/ebitengine/purego"
	"github.com/godbus/dbus/v5"
	"github.com/wailsapp/wails/v3/pkg/application"

	"splitway/internal/selfupdate"
)

// GTK4 resolves the icon by the .desktop basename, including under Wayland.
// The human-readable name is a separate GLib property. Set both before GTK
// opens its display, including for the standalone native QR viewer.
func setDesktopIdentity() {
	lib, err := purego.Dlopen("libgtk-4.so.1", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return // Wails reports missing GTK libraries at startup.
	}
	var appName, programName, iconName func(string)
	purego.RegisterLibFunc(&appName, lib, "g_set_application_name")
	purego.RegisterLibFunc(&programName, lib, "g_set_prgname")
	purego.RegisterLibFunc(&iconName, lib, "gtk_window_set_default_icon_name")
	programName(desktopID)
	appName(desktopName)
	iconName(desktopID)
}

func nativeFiles(app *application.App) desktopIO {
	return desktopIO{
		install: sendUpdate,
		// Run only on an explicit click. Systemd/polkit handles the desktop
		// authorization prompt. The application never acquires admin rights.
		activate: func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			return exec.CommandContext(ctx, "/usr/bin/systemctl", "--no-pager", "start", "splitway.socket").Run()
		},
		notify: desktopNotice,
		showQR: showNativeQR,
		open: func(label, pattern string) (string, error) {
			return app.Dialog.OpenFile().CanChooseFiles(true).AddFilter(label, pattern).AddFilter("All", "*").PromptForSingleSelection()
		},
		save: func(filename, pattern string) (string, error) {
			return app.Dialog.SaveFile().SetFilename(filename).AddFilter("SplitWay", pattern).PromptForSingleSelection()
		},
		readClipboard:  func() string { s, _ := app.Clipboard.Text(); return s },
		writeClipboard: app.Clipboard.SetText,
		openURL:        openProjectURL,
	}
}

// Let the desktop portal select the browser. The GUI profile never needs
// permission to execute a shell, an arbitrary browser or a handler from PATH.
func openProjectURL(target string) error {
	version, ok := strings.CutPrefix(target, releasePage+"v")
	if target != repositoryURL && (!ok || !selfupdate.Stable(version)) {
		return errors.New("invalid project link")
	}
	bus, err := dbus.SessionBus()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	obj := bus.Object("org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop")
	var ticket dbus.ObjectPath
	if err = obj.CallWithContext(ctx, "org.freedesktop.portal.OpenURI.OpenURI", 0, "", target, map[string]dbus.Variant{}).Store(&ticket); err != nil {
		return err
	}
	if !ticket.IsValid() {
		return errors.New("no browser request")
	}
	return nil
}
