package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"splitway/internal/ipc"
	"splitway/internal/store"
)

const backupFlag = "--backup-approve"
const shareFlag = "--share-copy"
const qrFlag = "--share-qr"

// PrepareShare never starts a helper and never receives a URI.
func (v *VPN) PrepareShare(subscriptionID, profileID, action, scope string) ShareReview {
	if installedUI() == "" {
		return ShareReview{Status: "denied"}
	}
	return v.prepareShare(ipc.ShareTarget{SubscriptionID: subscriptionID, ProfileID: profileID}, action, scope, time.Now(), v.call)
}

// ConfirmShare accepts only a dialog ID. The WebView cannot substitute an operation or target.
func (v *VPN) ConfirmShare(id string) string {
	if v.windowActive == nil || !v.windowActive() {
		v.CancelShare(id)
		return "canceled"
	}
	return v.confirmShare(id, time.Now(), elevateShare, sharedSequence)
}

// Only the fixed, per-machine installation can act as a helper. Check
// this again in the child. Never elevate a path supplied by the WebView.
func installedUI() string {
	self, err := os.Executable()
	if err != nil {
		return ""
	}
	return ipc.InstalledUIPath(self)
}

// SHELLEXECUTEINFOW, including the hIcon/hMonitor union.
type shellExecuteInfo struct {
	size, mask              uint32
	hwnd                    windows.HWND
	verb, file, params, dir *uint16
	show                    int32
	instance, idList        uintptr
	class                   *uint16
	key                     uintptr
	hotkey                  uint32
	icon                    uintptr
	process                 windows.Handle
}

var executeShare = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

func elevateShare(approval shareApproval) int {
	path := installedUI()
	if path == "" {
		return shareDenied
	}
	locator := store.NewID()
	listener, err := ipc.Listen(approvalPipe + locator)
	if err != nil {
		return shareFailed
	}
	defer listener.Close()
	flag := shareFlag
	if approval.Backup != nil {
		flag = backupFlag
	}
	if approval.Action == "qr" {
		flag = qrFlag
	}
	args := flag + " " + locator
	var si shellExecuteInfo
	si.size = uint32(unsafe.Sizeof(si))
	si.mask = 0x40 | 0x100 | 0x400 // SEE_MASK_NOCLOSEPROCESS | NOASYNC | FLAG_NO_UI
	si.verb, _ = windows.UTF16PtrFromString("runas")
	si.file, _ = windows.UTF16PtrFromString(path)
	si.params, _ = windows.UTF16PtrFromString(args)
	si.dir, _ = windows.UTF16PtrFromString(filepath.Dir(path))
	si.show = windows.SW_SHOWNORMAL
	if err := startShareProcess(&si); err != nil {
		switch {
		case errors.Is(err, windows.ERROR_CANCELLED):
			return shareCanceled
		case errors.Is(err, windows.ERROR_ACCESS_DENIED):
			return shareDenied
		}
		return shareFailed
	}
	defer func() { _ = windows.CloseHandle(si.process) }()
	if !sendApproval(listener, si.process, approval) {
		return shareDenied
	}
	wait, err := windows.WaitForSingleObject(si.process, 90000)
	var code uint32
	if err != nil || wait != windows.WAIT_OBJECT_0 || windows.GetExitCodeProcess(si.process, &code) != nil {
		return shareFailed
	}
	return int(code)
}

// Release COM before waiting so the STA never blocks its message queue.
func startShareProcess(si *shellExecuteInfo) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && !errors.Is(err, windows.Errno(1)) {
		return err
	}
	defer windows.CoUninitialize()
	ok, _, err := executeShare.Call(uintptr(unsafe.Pointer(si))) //nolint:gosec // Win32 receives a fixed SHELLEXECUTEINFOW for this synchronous call.
	if ok == 0 {
		return err
	}
	if si.process == 0 {
		return windows.ERROR_INVALID_HANDLE
	}
	return nil
}

// runShareHelper runs before Wails, single-instance forwarding and logging.
func runShareHelper(args []string) int {
	if len(args) != 2 || installedUI() == "" || !windows.GetCurrentProcessToken().IsElevated() {
		return shareDenied
	}
	approval, ok := receiveApproval(args[0], args[1])
	if !ok {
		return shareDenied
	}
	c, err := (&VPN{pipe: ipc.PipeName}).dial(context.Background())
	if err != nil {
		return shareFailed
	}
	defer c.Close()
	// Drain unsolicited events while the QR window is open.
	go func() {
		for range c.Events() {
		}
	}()
	call := func(method string, p, out any) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return c.Call(ctx, method, p, out)
	}
	if approval.Backup != nil {
		var ok bool
		if call("backup.approve", *approval.Backup, &ok) != nil || !ok {
			return shareDenied
		}
		return shareCopied
	}
	return shareWithConsent(approval.ShareExportParams, call, func(name, uri string) int {
		if approval.Action == "qr" {
			var settings store.Settings
			if call("settings.get", nil, &settings) != nil {
				return shareFailed
			}
			lang := uiLang(settings.Language)
			titleKey, warningKey := "share.subscription.qr", "share.scan"
			if approval.ProfileID != "" {
				titleKey, warningKey = "share.profile.qr", "share.scanProfile"
			}
			caption, warning := tr(lang, titleKey, name), tr(lang, warningKey)
			img, err := shareImage(uri, qrAvailableSide())
			if errors.Is(err, errQRSize) {
				return shareTooLong
			}
			if err != nil {
				return shareFailed
			}
			defer clear(img.Pix)
			if !showQRWindow(img, caption, warning) {
				return shareFailed
			}
			return shareShown
		}
		if !writeSharedClipboard(uri) {
			return shareWriteFailed
		}
		return shareCopied
	})
}
