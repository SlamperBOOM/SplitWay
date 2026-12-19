// Command updatehelper waits outside INSTALLFOLDER while MSI replaces the GUI.
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"

	"splitway/internal/ipc"
	"splitway/internal/selfupdate"
)

var clientVersion string // stamped alongside splitway-ui.exe

func main() {
	os.Exit(update(os.Args[1:]))
}

func update(args []string) int {
	if len(args) != 1 || !selfupdate.Newer(args[0], clientVersion) {
		return selfupdate.Failed
	}
	var elevation uint32
	var size uint32
	if windows.GetTokenInformation(windows.GetCurrentProcessToken(), windows.TokenElevation,
		(*byte)(unsafe.Pointer(&elevation)), 4, &size) != nil || elevation != 0 {
		return selfupdate.Failed
	}
	// Only the installed GUI can start this helper. Hold its process handle
	// to distinguish an MSI shutdown from a rejected UAC prompt.
	parent, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(os.Getppid()))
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

	result := verifiedLaunch(cache, clientVersion, args[0], selfupdate.PublicKey(), selfupdate.LockExecutable, runBundle)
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
	cmd := exec.Command(gui, selfupdate.ResultFlag, args[0], strconv.Itoa(result))
	cmd.Dir = filepath.Dir(gui)
	if cmd.Start() != nil {
		return selfupdate.Failed
	}
	_ = cmd.Process.Release()
	return result
}

func runBundle(path string) int {
	cmd := exec.Command(path, "/passive", "/norestart")
	cmd.Dir = filepath.Dir(path)
	if cmd.Start() != nil {
		return -1
	}
	if err := cmd.Wait(); err != nil && cmd.ProcessState == nil {
		return -1
	}
	return cmd.ProcessState.ExitCode()
}
