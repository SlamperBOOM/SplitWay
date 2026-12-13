package ipc

import (
	"net"
	"runtime"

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
