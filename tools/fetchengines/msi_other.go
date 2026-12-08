//go:build !windows

package main

import "os/exec"

func msiAdminCommand(msi, target string) *exec.Cmd {
	// #nosec G204 -- paths are a hash-verified MSI and a temporary directory.
	return exec.Command("msiexec", "/a", msi, "/qn", "TARGETDIR="+target)
}
