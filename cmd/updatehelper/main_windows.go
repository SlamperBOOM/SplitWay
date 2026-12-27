// Command updatehelper waits outside INSTALLFOLDER while MSI replaces the GUI.
package main

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/windows"

	"splitway/internal/ipc"
	"splitway/internal/selfupdate"
)

var clientVersion string // stamped alongside splitway-ui.exe

func main() {
	selfupdate.EnableLog()
	os.Exit(update(os.Args[1:]))
}

func update(args []string) int {
	if len(args) != 1 || !selfupdate.Newer(args[0], clientVersion) {
		return selfupdate.Failed
	}
	// TOKEN_ELEVATION holds one DWORD. Reject short reads and query failures.
	var elevation [4]byte
	var size uint32
	if windows.GetTokenInformation(windows.GetCurrentProcessToken(), windows.TokenElevation,
		&elevation[0], uint32(len(elevation)), &size) != nil || size != uint32(len(elevation)) || elevation != [4]byte{} {
		return selfupdate.Failed
	}
	// Only the installed GUI can start this helper. Hold its process handle
	// to distinguish an MSI shutdown from a rejected UAC prompt.
	selfupdate.Trace("helper checking parent", "version", args[0])
	pid := os.Getppid()
	if pid <= 0 || pid > math.MaxUint32 {
		return selfupdate.Failed
	}
	parent, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return selfupdate.Failed
	}
	defer func() { _ = windows.CloseHandle(parent) }()
	var image [32768]uint16
	size = uint32(len(image))
	if windows.QueryFullProcessImageName(parent, 0, &image[0], &size) != nil {
		return selfupdate.Failed
	}
	gui := ipc.InstalledUIPath(windows.UTF16ToString(image[:size]))
	cache, err := selfupdate.CacheDir()
	if gui == "" || err != nil {
		return selfupdate.Failed
	}

	selfupdate.Trace("helper verifying package", "version", args[0])
	result := verifiedLaunch(cache, clientVersion, args[0], selfupdate.PublicKey(), selfupdate.LockExecutable, runBundle)
	selfupdate.Trace("helper result", "version", args[0], "code", result)
	state, err := windows.WaitForSingleObject(parent, 0)
	if err != nil {
		return selfupdate.Failed
	}
	if state != windows.WAIT_OBJECT_0 {
		// Old GUI is still there. It will consume this exit status itself.
		if result == selfupdate.Success {
			return selfupdate.Failed
		}
		return result
	}
	if ipc.InstalledUIPath(gui) == "" {
		return selfupdate.Failed
	}
	// InstalledUIPath rechecked the fixed Program Files executable. Newer validates the version.
	cmd := exec.Command(gui, selfupdate.ResultFlag, args[0], strconv.Itoa(result)) // #nosec G204 G702
	cmd.Dir = filepath.Dir(gui)
	if err := cmd.Start(); err != nil {
		selfupdate.Failure("ui_restart", err)
		return selfupdate.Failed
	}
	_ = cmd.Process.Release()
	return result
}

func runBundle(path string) int {
	cmd := exec.Command(path, "/passive", "/norestart") // #nosec G702 -- verifiedLaunch locks the installer and checks its hash against the signed manifest.
	cmd.Dir = filepath.Dir(path)
	if err := cmd.Start(); err != nil {
		selfupdate.Failure("installer_start", err)
		return -1
	}
	selfupdate.Trace("installer started")
	if err := cmd.Wait(); err != nil && cmd.ProcessState == nil {
		selfupdate.Failure("installer_wait", err)
		return -1
	}
	selfupdate.Trace("installer exited", "exit_code", cmd.ProcessState.ExitCode())
	return cmd.ProcessState.ExitCode()
}
