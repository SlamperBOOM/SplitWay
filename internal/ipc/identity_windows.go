package ipc

import (
	"net"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/sys/windows"
)

var impersonatePipeClient = windows.NewLazySystemDLL("advapi32.dll").NewProc("ImpersonateNamedPipeClient")

// identifyPipe reads the token of the last message on this specific pipe.
// No process lookup or PID supplied by a caller can authorize a backup.
func identifyPipe(c net.Conn) (Identity, error) {
	f, ok := c.(interface{ Fd() uintptr })
	if !ok {
		return Identity{}, windows.ERROR_INVALID_HANDLE
	}

	// Isolate impersonation. If RevertToSelf fails, exiting a locked
	// goroutine destroys that OS thread instead of returning it to Go.
	type result struct {
		who Identity
		err error
	}
	done := make(chan result, 1)
	go func() {
		runtime.LockOSThread()
		if ok, _, err := impersonatePipeClient.Call(f.Fd()); ok == 0 {
			runtime.UnlockOSThread()
			done <- result{err: err}
			return
		}
		var token windows.Token
		err := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_QUERY, true, &token)
		if revert := windows.RevertToSelf(); revert != nil {
			if err == nil {
				_ = token.Close()
			}
			done <- result{err: revert}
			return
		}
		runtime.UnlockOSThread()
		if err != nil {
			done <- result{err: err}
			return
		}
		defer token.Close()
		who, err := tokenIdentity(token)
		done <- result{who, err}
	}()
	r := <-done
	if r.err == nil && r.who.SID != "" {
		r.who.InstalledUI = installedPipeClient(windows.Handle(f.Fd()))
	}
	return r.who, r.err
}

func tokenIdentity(token windows.Token) (Identity, error) {
	user, err := token.GetTokenUser()
	if err != nil {
		return Identity{}, err
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return Identity{}, err
	}
	member, err := token.IsMember(admins)
	if err != nil {
		return Identity{}, err
	}
	return Identity{SID: user.User.Sid.String(), Administrator: member && token.IsElevated()}, nil
}

// This check supplements the elevated token. A PID or path from a request
// must never authorize the export of secrets.
func installedPipeClient(pipe windows.Handle) bool {
	var pid uint32
	if windows.GetNamedPipeClientProcessId(pipe, &pid) != nil || pid == 0 {
		return false
	}
	return isInstalledUIProcess(pid)
}

// InstalledUIServer authenticates the non-elevated end of a one-shot approval pipe.
// Accept only the protected executable in the same interactive Windows session.
func InstalledUIServer(conn net.Conn) bool {
	pid, err := pipeServerPID(conn)
	if err != nil || pid == 0 || pid == windows.GetCurrentProcessId() {
		return false
	}
	var self, peer uint32
	return windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &self) == nil && self != 0 &&
		windows.ProcessIdToSessionId(pid, &peer) == nil && peer == self && isInstalledUIProcess(pid)
}

func isInstalledUIProcess(pid uint32) bool {
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(proc) }()
	var image [32768]uint16
	size := uint32(len(image))
	if windows.QueryFullProcessImageName(proc, 0, &image[0], &size) != nil {
		return false
	}
	return InstalledUIPath(windows.UTF16ToString(image[:size])) != ""
}

// InstalledUIPath returns the fixed machine-wide executable only for an
// exact match without reparse points, both at launch and on the pipe.
func InstalledUIPath(image string) string {
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFilesX64, 0)
	if err != nil || !filepath.IsAbs(root) {
		return ""
	}
	dir := filepath.Join(root, "Splitway")
	path := filepath.Join(dir, "splitway-ui.exe")
	if !strings.EqualFold(filepath.Clean(image), path) {
		return ""
	}
	for _, s := range []string{root, dir, path} {
		p, err := windows.UTF16PtrFromString(s)
		if err != nil {
			return ""
		}
		attrs, err := windows.GetFileAttributes(p)
		if err != nil || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return ""
		}
	}
	return path
}
