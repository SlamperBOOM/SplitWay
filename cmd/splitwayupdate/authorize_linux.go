//go:build linux && !android

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Identify the actual caller of the authenticated local socket. A pid alone
// may have been reused while we verified the signed package. Polkit also
// requires the uid and start time for race-resistant process identification.
func subject(c *net.UnixConn) (string, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return "", errInvalid
	}
	var peer *unix.Ucred
	var e error
	if err = raw.Control(func(fd uintptr) {
		peer, e = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil || e != nil || peer == nil || peer.Pid <= 1 || peer.Uid == 0 || peer.Uid == ^uint32(0) {
		return "", errInvalid
	}
	proc, err := os.OpenRoot("/proc")
	if err != nil {
		return "", errInvalid
	}
	defer proc.Close()
	data, err := proc.ReadFile(strconv.Itoa(int(peer.Pid)) + "/stat")
	if err != nil {
		return "", errInvalid
	}
	// Field 2 (comm) is parenthesized and may contain spaces and ')' itself.
	i := strings.LastIndexByte(string(data), ')')
	if i < 0 {
		return "", errInvalid
	}
	fields := strings.Fields(string(data[i+1:]))
	if len(fields) < 20 {
		return "", errInvalid
	}
	if _, err = strconv.ParseUint(fields[19], 10, 64); err != nil {
		return "", errInvalid
	}
	return fmt.Sprintf("%d,%s,%d", peer.Pid, fields[19], peer.Uid), nil
}

var errCancelled = errors.New("authorization declined")

// Always require a fresh administrative decision for a signed update. Do
// not ask for a password or present a dialog for untrusted or stale inputs.
func authorize(c *net.UnixConn, initial string) error {
	if current, err := subject(c); err != nil || current != initial {
		return errInvalid
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/pkcheck", "--action-id", "com.splitway.install-update", "--process", initial, "--allow-user-interaction") // #nosec G204 -- kernel peer credentials and start time, all numeric.
	if err := cmd.Run(); err != nil {
		return errCancelled
	}
	if current, err := subject(c); err != nil || current != initial {
		return errInvalid
	}
	return nil
}
