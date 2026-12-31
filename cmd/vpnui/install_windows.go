package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"splitway/internal/selfupdate"
)

func (d *downloadState) startInstall(version string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.progress.Version != version || d.progress.Phase != updateReady {
		return false
	}
	d.progress.Phase = updateInstalling
	return true
}

func (d *downloadState) installResult(version string, code int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.progress = UpdateProgress{Version: version, Phase: "installFailed"}
	selfupdate.Trace("install result", "version", version, "code", code)
	switch code {
	case selfupdate.Cancelled:
		d.progress.Phase = "installCancelled"
	case selfupdate.Reboot:
		d.progress.Phase = "reboot"
	case selfupdate.Success:
		d.progress.Phase = updateInstalling
		d.pendingStartup = true
	}
}

// A command line result is informational only. It never authorizes installation.
func (d *downloadState) receiveResult(args []string) {
	if len(args) != 3 || args[0] != selfupdate.ResultFlag || !selfupdate.Stable(args[1]) {
		return
	}
	code, err := strconv.Atoi(args[2])
	if err == nil {
		d.installResult(args[1], code)
	}
}

func (d *downloadState) verifyStartup(ui, svc string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.pendingStartup {
		return false
	}
	d.pendingStartup = false
	d.progress.Phase = "installFailed"
	if ui == d.progress.Version && svc == ui {
		d.progress.Phase = "installed"
	}
	selfupdate.Trace("startup verification", "version", d.progress.Version, "result", d.progress.Phase, "ui_match", ui == d.progress.Version, "service_match", svc == d.progress.Version)
	return true
}

// Copy the installed helper out of MSI's way, then hash the locked copy
// against the installed file before starting it with the GUI's own token.
func runUpdateHelper(gui, current, version string) (result int) {
	step := "helper_cache"
	defer func() {
		if result == selfupdate.Failed {
			selfupdate.Trace("helper failed", "stage", step)
		}
	}()
	cache, err := selfupdate.CacheDir()
	if err != nil || !selfupdate.Newer(version, current) || gui == "" {
		return selfupdate.Failed
	}
	stage := filepath.Join(cache, version)
	dir, err := os.OpenRoot(stage)
	if err != nil {
		selfupdate.Failure("helper_open_stage", err)
		return selfupdate.Failed
	}
	defer dir.Close()
	step = "helper_copy"
	src, err := os.Open(filepath.Join(filepath.Dir(gui), selfupdate.Helper))
	if err != nil {
		selfupdate.Failure("helper_open_source", err)
		return selfupdate.Failed
	}
	if err := dir.Remove(selfupdate.Helper); err != nil && !os.IsNotExist(err) {
		selfupdate.Failure("helper_remove_previous", err)
		_ = src.Close()
		return selfupdate.Failed
	}
	out, err := dir.OpenFile(selfupdate.Helper, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		selfupdate.Failure("helper_create", err)
		_ = src.Close()
		return selfupdate.Failed
	}
	// Cleanup must not mask the install result. The next attempt retries removal.
	defer func() { _ = dir.Remove(selfupdate.Helper) }()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), src)
	if err := errors.Join(err, out.Close(), src.Close()); err != nil {
		selfupdate.Failure("helper_copy", err)
		return selfupdate.Failed
	}
	if n == 0 {
		selfupdate.Trace("helper source empty")
		return selfupdate.Failed
	}
	path := filepath.Join(stage, selfupdate.Helper)
	step = "helper_verify"
	locked, err := selfupdate.LockExecutable(path)
	if err != nil {
		selfupdate.Failure("helper_lock_copy", err)
		return selfupdate.Failed
	}
	defer locked.Close()
	got := sha256.New()
	if copied, err := io.Copy(got, io.LimitReader(locked, n+1)); err != nil || copied != n || !bytes.Equal(h.Sum(nil), got.Sum(nil)) {
		return selfupdate.Failed
	}
	step = "helper_start"
	cmd := exec.Command(path, version) // #nosec G204 -- locked copy matches the installed helper's hash above.
	cmd.Dir = stage
	if err := cmd.Start(); err != nil {
		selfupdate.Failure("helper_start", err)
		return selfupdate.Failed
	}
	// The MSI normally ends this process. If it did not, keep this GUI alive.
	selfupdate.Trace("helper started", "version", version)
	step = "helper_exit"
	_ = cmd.Wait()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() == selfupdate.Success {
		return selfupdate.Failed
	}
	return cmd.ProcessState.ExitCode()
}
