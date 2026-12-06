package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	win "golang.org/x/sys/windows"

	"customvpnclient/internal/engine/openvpn"
	"customvpnclient/internal/platform/windows"
	"customvpnclient/internal/store"
)

// install registers the service and prepares the OpenVPN exit: driver package and the client's
// own adapter (002 contracts/vpnsvc-install.md). Idempotent; the error names the failed step so
// the MSI shows it and rolls back (FR-006).
func install() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := windows.InstallService(exe); err != nil && !errors.Is(err, windows.ErrServiceExists) {
		return fmt.Errorf("register service: %w", err)
	}
	if err := windows.GrantGUIControl(); err != nil {
		return fmt.Errorf("let the GUI start and stop the service: %w", err)
	}
	e := findEngines()
	if e.lockErr != nil {
		return fmt.Errorf("engines.lock: %w", e.lockErr)
	}
	if err := e.lock.VerifyBinary(e.dcoInf); err != nil {
		return fmt.Errorf("verify driver package: %w", err)
	}
	if err := windows.InstallDcoDriver(e.dcoInf); err != nil {
		return fmt.Errorf("install ovpn-dco driver: %w", err)
	}
	if err := e.lock.VerifyBinary(e.tapctl); err != nil {
		return fmt.Errorf("verify tapctl.exe: %w", err)
	}
	// A major upgrade skips the old version's uninstall, so the adapter under its old name stays.
	if present(e.tapctl, openvpn.OldDCOAdapter) {
		out, err := tapctl(e.tapctl, "delete", openvpn.OldDCOAdapter)
		installLog(fmt.Sprintf("tapctl delete %s: %s (error %v)", openvpn.OldDCOAdapter, strings.TrimSpace(out), err))
	}
	if present(e.tapctl, openvpn.DCOAdapter) {
		return nil
	}
	out, err := tapctl(e.tapctl, "create", "--hwid", "ovpn-dco", "--name", openvpn.DCOAdapter)
	if err != nil {
		return fmt.Errorf("create adapter %s: %w", openvpn.DCOAdapter, err)
	}
	// On a fresh install the adapter was missing right after setup (002 clean VM run, cause
	// unknown). Wait for it and record what happened; a connect recreates it if still missing.
	for i := 0; i < 30 && !present(e.tapctl, openvpn.DCOAdapter); i++ {
		time.Sleep(500 * time.Millisecond)
	}
	names, lerr := windows.DcoAdapters(e.tapctl)
	installLog(fmt.Sprintf("tapctl create: %s; ovpn-dco adapters now: %q (list error %v)", strings.TrimSpace(out), names, lerr))
	return nil
}

func present(tapctlPath, name string) bool {
	names, err := windows.DcoAdapters(tapctlPath)
	return err == nil && slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) })
}

// installLog appends one line to logs\install.log; install runs before the service logs exist.
func installLog(line string) {
	dir := filepath.Join(store.DefaultDir(), "logs")
	if os.MkdirAll(dir, 0o750) != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "install.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) // #nosec G304 -- fixed path
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().Format(time.RFC3339), line)
}

// uninstall is best effort: every step runs and the first error is reported. The driver package
// stays when another program may use it (FR-006).
func uninstall() error {
	var first error
	note := func(step string, err error) {
		if err != nil {
			fmt.Fprintf(os.Stderr, "vpnsvc: %s: %v\n", step, err)
			if first == nil {
				first = fmt.Errorf("%s: %w", step, err)
			}
		}
	}
	note("remove the logon entry", guiAutostart().Set(false))
	note("remove the service", windows.UninstallService())
	e := findEngines()
	others := true // unknown means keep the driver
	if e.lock.VerifyBinary(e.tapctl) == nil {
		if present(e.tapctl, openvpn.DCOAdapter) {
			_, err := tapctl(e.tapctl, "delete", openvpn.DCOAdapter)
			note("delete adapter "+openvpn.DCOAdapter, err)
			// The adapter can outlive tapctl briefly; an install right after (0.2.0/0.2.1 upgrades
			// still run this) would take the dying adapter for its own (002 lab run 2).
			for i := 0; i < 50 && present(e.tapctl, openvpn.DCOAdapter); i++ {
				time.Sleep(200 * time.Millisecond)
			}
		}
		o, err := windows.OtherDcoAdapters(e.tapctl, openvpn.DCOAdapter)
		note("list ovpn-dco adapters", err)
		others = err != nil || o
	}
	note("remove ovpn-dco driver", windows.RemoveDcoDriver(others))
	return first
}

// purge deletes the data folder (profiles, keys, rules, settings, logs). The installer runs it
// after uninstall only when the user ticked "delete my data"; the service is already gone.
func purge() error {
	dir := store.DefaultDir()
	if !filepath.IsAbs(dir) { // %ProgramData% unset: never delete relative to the working folder
		return fmt.Errorf("data folder %q is not an absolute path", dir)
	}
	return os.RemoveAll(dir)
}

func tapctl(bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...) // #nosec G204 -- pinned, hash-verified binary
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: win.CREATE_NO_WINDOW}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}
