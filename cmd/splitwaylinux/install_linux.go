//go:build linux && !android

package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"splitway/internal/platform/linux"
	"splitway/internal/selfupdate"
	"time"
)

// The UI stays unprivileged. The update unit checks the signature, package,
// local state and caller, then asks polkit for a fresh admin decision.
func sendUpdate(ctx context.Context, in io.Reader) error {
	d := net.Dialer{Timeout: 5 * time.Second}
	conn, err := d.DialContext(ctx, "unix", selfupdate.LinuxSocket)
	if err != nil {
		return err
	}
	defer conn.Close()
	c := conn.(*net.UnixConn)
	if err = linux.CheckPeer(c, true); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		if err = c.SetDeadline(deadline); err != nil {
			return err
		}
	}
	if _, err = io.Copy(c, in); err != nil {
		return err
	}
	if err = c.CloseWrite(); err != nil {
		return err
	}
	reply, err := bufio.NewReader(io.LimitReader(c, 32)).ReadString('\n')
	if err != nil {
		return err
	}
	switch reply {
	case "installed\n":
		return nil
	case "cancelled\n":
		return errInstallCancelled
	}
	return errors.New("installation rejected")
}
