package windows

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	win "golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The ovpn-dco driver package record (002 data-model.md, contracts/vpnsvc-install.md).
const (
	dcoRegPath       = `SOFTWARE\Splitway`
	dcoRegName       = "DcoDriver"       // published package name, oemNN.inf
	dcoRegShared     = "DcoDriverShared" // 1: the package was in the store before our install
	openVPNRegPath   = `SOFTWARE\OpenVPN`
	errSuccessReboot = 3010
)

// InstallDcoDriver adds the verified driver package to the driver store and records its
// published name. It does not bind a device: tapctl creates the adapter afterwards and Plug and
// Play picks the best-ranked installed version, so a newer driver of another program is never
// replaced (FR-006). The caller verifies inf against engines.lock first.
func InstallDcoDriver(inf string) error {
	infDir := filepath.Join(os.Getenv("SystemRoot"), "INF")
	before := findPublishedDriver(infDir, inf)
	if err := pnputil("/add-driver", inf); err != nil {
		return err
	}
	name := findPublishedDriver(infDir, inf)
	if name == "" {
		return fmt.Errorf("pnputil reported success but %s is not in the driver store", filepath.Base(inf))
	}
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, dcoRegPath, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	recorded, _, _ := k.GetStringValue(dcoRegName)
	recShared, _, _ := k.GetIntegerValue(dcoRegShared)
	shared := uint32(0)
	if dcoDriverShared(before, recorded, recShared == 1) {
		shared = 1
	}
	if err := k.SetStringValue(dcoRegName, name); err != nil {
		return err
	}
	if err := k.SetDWordValue(dcoRegShared, shared); err != nil {
		return err
	}
	// An upgrade to a new driver version leaves the old package in the store. Without /force,
	// pnputil refuses while a device still uses it; then it stays, which is harmless.
	if old := staleDcoDriver(recorded, recShared == 1, name); old != "" {
		_ = pnputil("/delete-driver", old)
	}
	return nil
}

// staleDcoDriver returns the package to delete after installing now: the previously recorded
// package when it was the client's own (not shared, 002 FR-006) and is not the one just added.
func staleDcoDriver(recorded string, recordedShared bool, now string) string {
	if recorded == "" || recordedShared || strings.EqualFold(recorded, now) {
		return ""
	}
	return recorded
}

// DcoDriverInstalled reports whether the driver package inf is in the driver store (003 US13):
// a published oemNN.inf with the same content. A user can delete it with pnputil.
func DcoDriverInstalled(inf string) bool {
	return findPublishedDriver(filepath.Join(os.Getenv("SystemRoot"), "INF"), inf) != ""
}

// RemoveDcoDriver deletes the recorded driver package unless it is shared (FR-006) and removes
// the record either way. otherAdapters reports ovpn-dco adapters besides the client's own.
// Without /force, pnputil itself refuses while a device still uses the package.
func RemoveDcoDriver(otherAdapters bool) error {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, dcoRegPath, registry.QUERY_VALUE|registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer k.Close()
	name, _, _ := k.GetStringValue(dcoRegName)
	shared, _, _ := k.GetIntegerValue(dcoRegShared)
	if name != "" && !shouldDeleteDcoDriver(shared == 1, otherAdapters, openVPNInstalled()) {
		// Kept: the record stays, so a later install still knows the package is ours and a later
		// uninstall can remove it (002 lab run 6: a dropped record turned ours into "shared").
		return nil
	}
	_ = k.DeleteValue(dcoRegName)
	_ = k.DeleteValue(dcoRegShared)
	if name == "" {
		return nil
	}
	return pnputil("/delete-driver", name)
}

// DcoAdapters runs `tapctl list --hwid ovpn-dco` and returns the names of the ovpn-dco adapters
// that are present. Unlike an alias lookup, it never reports a removed (phantom) interface.
func DcoAdapters(tapctl string) ([]string, error) {
	return DcoAdaptersContext(context.Background(), tapctl)
}

// DcoAdaptersContext bounds the adapter lookup by the session's connection or cleanup deadline.
func DcoAdaptersContext(ctx context.Context, tapctl string) ([]string, error) {
	cmd := exec.CommandContext(ctx, tapctl, "list", "--hwid", "ovpn-dco") // #nosec G204 -- pinned, hash-verified binary
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: win.CREATE_NO_WINDOW}
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("tapctl list: %w", err)
	}
	return dcoAdapterNames(string(out)), nil
}

// OtherDcoAdapters reports ovpn-dco adapters other than own.
func OtherDcoAdapters(tapctl, own string) (bool, error) {
	names, err := DcoAdapters(tapctl)
	for _, n := range names {
		if !strings.EqualFold(n, own) {
			return true, err
		}
	}
	return false, err
}

func shouldDeleteDcoDriver(shared, otherAdapters, openVPNInstalled bool) bool {
	return !shared && !otherAdapters && !openVPNInstalled
}

func dcoDriverShared(before, recorded string, recordedShared bool) bool {
	if before == "" {
		return false
	}
	if before == recorded {
		return recordedShared
	}
	return true
}

// dcoAdapterNames parses tapctl list output: one line per adapter.
func dcoAdapterNames(out string) []string {
	var names []string
	for _, line := range strings.Split(out, "\n") {
		// "{GUID}<tab>name<tab>hardware ID"
		if f := strings.Split(strings.TrimSpace(line), "\t"); len(f) >= 2 {
			names = append(names, strings.TrimSpace(f[1]))
		}
	}
	return names
}

// findPublishedDriver returns the oemNN.inf in infDir whose bytes equal inf: the driver store
// publishes the package's INF unchanged under that name. Comparing content keeps this
// independent of pnputil's localized output.
func findPublishedDriver(infDir, inf string) string {
	want, err := os.ReadFile(inf) // #nosec G304 -- install-folder path, verified by the caller
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(want)
	matches, _ := filepath.Glob(filepath.Join(infDir, "oem*.inf"))
	for _, m := range matches {
		b, err := os.ReadFile(m) // #nosec G304 G703 -- system INF folder
		if err == nil && sha256.Sum256(b) == sum {
			return filepath.Base(m)
		}
	}
	return ""
}

func openVPNInstalled() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, openVPNRegPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	_ = k.Close()
	return true
}

func pnputil(args ...string) error {
	exe := filepath.Join(os.Getenv("SystemRoot"), "System32", "pnputil.exe")
	cmd := exec.Command(exe, args...) // #nosec G204 G702 -- system tool, fixed verbs, install-folder paths
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: win.CREATE_NO_WINDOW}
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == errSuccessReboot {
		return nil
	}
	if err != nil {
		return fmt.Errorf("pnputil %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}
