//go:build linux && !android

// Invoked through polkit for a user-confirmed Linux update. The caller and
// cache are untrusted. Authenticate everything again in a root-owned directory.
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"splitway/internal/selfupdate"
)

var errInvalid = errors.New("invalid Linux update")

func main() {
	// Accept only a connected systemd socket, never paths or command-line options.
	if os.Geteuid() != 0 || len(os.Args) != 1 {
		os.Exit(1)
	}
	os.Clearenv()
	_ = os.Setenv("PATH", "/usr/sbin:/usr/bin:/sbin:/bin")
	_ = os.Setenv("LC_ALL", "C")
	_ = os.Setenv("DEBIAN_FRONTEND", "noninteractive")
	_ = os.Setenv("HOME", "/root")
	if os.Chdir("/") != nil {
		os.Exit(1)
	}
	conn, err := net.FileConn(os.Stdin)
	if err != nil {
		os.Exit(1)
	}
	defer conn.Close()
	c, ok := conn.(*net.UnixConn)
	if !ok || c.LocalAddr().String() != selfupdate.LinuxSocket {
		return
	}
	if err = c.SetReadDeadline(time.Now().Add(2 * time.Minute)); err != nil {
		return
	}
	initial, err := subject(c)
	if err != nil {
		return
	}
	version, err := readVersion(c)
	if err == nil {
		err = apply(version, c, func() error { return authorize(c, initial) })
	}
	reply := "error\n"
	switch {
	case err == nil:
		reply = "installed\n"
	case errors.Is(err, errCancelled):
		reply = "cancelled\n"
	}
	_, _ = io.WriteString(c, reply)
}

func readVersion(in io.Reader) (string, error) {
	var header [1]byte
	if _, err := io.ReadFull(in, header[:]); err != nil || header[0] == 0 || header[0] > 48 {
		return "", errInvalid
	}
	data := make([]byte, header[0])
	if _, err := io.ReadFull(in, data); err != nil || !selfupdate.Stable(string(data)) {
		return "", errInvalid
	}
	return string(data), nil
}

func readUpdate(in io.Reader, dst io.Writer, version string, key ed25519.PublicKey) error {
	var header [4]byte
	if _, err := io.ReadFull(in, header[:]); err != nil {
		return errInvalid
	}
	n := binary.BigEndian.Uint32(header[:])
	if n == 0 || n > selfupdate.MaxManifest {
		return errInvalid
	}
	data := make([]byte, n)
	sig := make([]byte, ed25519.SignatureSize)
	if _, err := io.ReadFull(in, data); err != nil {
		return errInvalid
	}
	if _, err := io.ReadFull(in, sig); err != nil {
		return errInvalid
	}
	m, err := selfupdate.VerifyDebian(key, data, sig, version)
	if err != nil {
		return errInvalid
	}
	return selfupdate.CopyVerified(context.Background(), in, dst, m, nil)
}

func apply(version string, stdin io.Reader, confirm func() error) error {
	root, err := os.MkdirTemp("/var/tmp", "splitway-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	file := filepath.Join(root, "splitway.deb")
	dir, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	f, err := dir.OpenFile(filepath.Base(file), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	err = readUpdate(stdin, f, version, selfupdate.PublicKey())
	if errors.Join(err, f.Close()) != nil {
		return errInvalid
	}
	if err := validatePackage(file, version); err != nil {
		return err
	}
	if err := confirm(); err != nil {
		return err
	}
	// Check both the installed version and network state again after the
	// interactive prompt. No caller-supplied path reaches apt.
	if err := validatePackage(file, version); err != nil {
		return err
	}
	// Allow the sandboxed _apt user to read the authenticated public installer.
	if err := dir.Chmod(filepath.Base(file), 0644); err != nil { // #nosec G302 -- no user data.
		return err
	}
	if err := dir.Chmod(".", 0711); err != nil { // #nosec G302 -- allow _apt to traverse, not list.
		return err
	}
	return exec.Command("/usr/bin/apt-get", "-y", "--no-remove", "-o", "DPkg::Lock::Timeout=60", "install", file).Run() // #nosec G204 -- fixed command and authenticated absolute package path.
}

func verifyCandidate(file, version string) error {
	if !selfupdate.Stable(version) || len(version) > 48 {
		return errInvalid
	}
	for _, field := range []struct{ key, value string }{
		{"Package", "splitway"}, {"Architecture", "amd64"}, {"Version", version},
	} {
		raw, err := exec.Command("/usr/bin/dpkg-deb", "--field", file, field.key).Output() // #nosec G204 -- verified root-owned package and fixed fields.
		if err != nil || strings.TrimSpace(string(raw)) != field.value {
			return errInvalid
		}
	}
	// Enforce an upgrade against the installed package, not the version
	// claimed by a UI that may have been running for a long time.
	installed, err := exec.Command("/usr/bin/dpkg-query", "-W", "-f=${Version}", "splitway").Output()
	if err != nil || len(installed) == 0 || exec.Command("/usr/bin/dpkg", "--compare-versions", version, "gt", string(installed)).Run() != nil { // #nosec G204 G702 -- signed numeric stable version against dpkg database, no shell.
		return errInvalid
	}
	return nil
}

func validatePackage(file, version string) error {
	if err := verifyCandidate(file, version); err != nil {
		return err
	}
	for _, iface := range []string{"sw-vpn0", "Splitway-Rules"} {
		if _, err := os.Stat("/sys/class/net/" + iface); !os.IsNotExist(err) {
			return errInvalid
		}
	}
	tables, err := exec.Command("/usr/sbin/nft", "list", "tables").Output()
	if err != nil || strings.Contains(string(tables), "table inet splitway_guard") {
		return errInvalid
	}
	return nil
}
