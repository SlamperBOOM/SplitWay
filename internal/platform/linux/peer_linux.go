//go:build linux && !android

package linux

import (
	"errors"
	"net"

	"golang.org/x/sys/unix"
)

// CheckPeer authenticates the other end independently of the payload.
// systemd restricts client admission to the splitway group via the socket mode.
func CheckPeer(c *net.UnixConn, wantService bool) error {
	_, err := PeerUID(c, wantService)
	return err
}

func PeerUID(c *net.UnixConn, wantService bool) (uint32, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *unix.Ucred
	var sockErr error
	if err = raw.Control(func(fd uintptr) { cred, sockErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) }); err != nil {
		return 0, err
	}
	if sockErr != nil || cred == nil || cred.Pid <= 0 || (cred.Uid == 0) != wantService || cred.Uid == ^uint32(0) {
		return 0, errors.New("unauthorized peer")
	}
	return cred.Uid, nil
}
