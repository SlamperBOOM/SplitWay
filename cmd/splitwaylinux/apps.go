//go:build (linux && !android) || darwin

package main

import (
	"encoding/binary"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"splitway/internal/platform/linux"
	"splitway/internal/rules"
)

// The desktop resolves aliases once and inspects a bounded ELF header.
// Scripts appear as their interpreter in /proc and cannot match by path.
func executable(path string) (string, error) {
	if !rules.IsUnixApp(path) {
		return "", linux.ErrApp
	}
	if _, err := rules.Normalize(rules.Rule{Kind: rules.App, Value: path}); err != nil {
		return "", linux.ErrApp
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil || !linux.AppAvailable(real) || unix.Access(real, unix.X_OK) != nil {
		return "", linux.ErrApp
	}
	f, err := os.OpenFile(real, os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return "", linux.ErrApp
	}
	defer f.Close()
	var h [52]byte
	if _, err := io.ReadFull(f, h[:]); err != nil || !executableHeader(h) {
		return "", linux.ErrApp
	}
	return real, nil
}

func executableHeader(h [52]byte) bool {
	if string(h[:4]) != "\x7fELF" || h[5] != 1 || h[6] != 1 {
		return false
	}
	typ, machine := binary.LittleEndian.Uint16(h[16:]), binary.LittleEndian.Uint16(h[18:])
	if typ != 2 && typ != 3 {
		return false
	} // ET_EXEC or ET_DYN (PIE)
	// Shared libraries normally have no entry point.
	return h[4] == 2 && machine == 62 && binary.LittleEndian.Uint64(h[24:]) != 0 ||
		h[4] == 1 && machine == 3 && binary.LittleEndian.Uint32(h[24:]) != 0
}

// Re-check stored paths without silently following a changed symlink.
func checkExecutables(entries []rules.Rule) error {
	for _, r := range entries {
		if r.Kind == rules.App {
			if p, err := executable(r.Value); err != nil || p != r.Value {
				return linux.ErrApp
			}
		}
	}
	return nil
}

func (v *VPN) MissingPaths(paths []string) []string {
	missing := []string{}
	for _, p := range paths {
		if resolved, err := executable(p); err != nil || resolved != p {
			missing = append(missing, p)
		}
	}
	return missing
}
