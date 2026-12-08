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

	"splitway/internal/engine/openvpn"
	"splitway/internal/platform/windows"
	"splitway/internal/store"
)

// install registers the service and installs the ovpn-dco driver package (002
// contracts/vpnsvc-install.md) and ensures the OpenVPN adapter is ready before setup finishes.
// Setup keeps any existing Splitway-OpenVPN device.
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
	if err := e.lock.VerifyBinary(e.tapctl); err != nil {
		return fmt.Errorf("verify tapctl.exe: %w", err)
	}
	if err := e.lock.VerifyBinary(e.dcoInf); err != nil {
		return fmt.Errorf("verify driver package: %w", err)
	}
	deleted, err := deleteOwnAdapters(e.tapctl, false)
	if len(deleted) > 0 || err != nil {
		installLog(fmt.Sprintf("deleted adapters %q (error %v)", deleted, err))
	}
	if err := windows.InstallDcoDriver(e.dcoInf); err != nil {
		return fmt.Errorf("install ovpn-dco driver: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := openvpn.New(e.openVPN, e.tapctl, "", e.lock).EnsureAdapter(ctx); err != nil {
		return fmt.Errorf("prepare the OpenVPN adapter: %w", err)
	}
	return nil
}

// ownAdapters always selects the legacy alias and can include the current one for removal.
func ownAdapters(listed []string, includeCurrent bool) []string {
	var own []string
	for _, n := range listed {
		if strings.EqualFold(n, openvpn.OldDCOAdapter) || (includeCurrent && strings.EqualFold(n, openvpn.DCOAdapter)) {
			own = append(own, n)
		}
	}
	return own
}

// deleteOwnAdapters deletes the client's ovpn-dco adapters and waits (at most 10 s each) until
// tapctl no longer lists them: an adapter can outlive tapctl briefly (002 lab run 2). The caller
// verified tapctl.exe.
func deleteOwnAdapters(tapctlPath string, includeCurrent bool) ([]string, error) {
	names, err := windows.DcoAdapters(tapctlPath)
	if err != nil {
		return nil, err
	}
	var deleted []string
	var errs []error
	for _, n := range ownAdapters(names, includeCurrent) {
		if _, err := tapctl(tapctlPath, "delete", n); err != nil {
			errs = append(errs, fmt.Errorf("delete adapter %s: %w", n, err))
			continue
		}
		for i := 0; i < 50 && present(tapctlPath, n); i++ {
			time.Sleep(200 * time.Millisecond)
		}
		deleted = append(deleted, n)
	}
	return deleted, errors.Join(errs...)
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
			fmt.Fprintf(os.Stderr, "splitway-svc: %s: %v\n", step, err)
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
		_, err := deleteOwnAdapters(e.tapctl, true)
		note("delete adapters", err)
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
