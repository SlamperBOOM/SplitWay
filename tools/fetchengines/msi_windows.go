package main

import (
	"fmt"
	"os/exec"
	"syscall"
)

func msiAdminCommand(msi, target string) *exec.Cmd {
	cmd := exec.Command("msiexec.exe")
	// Windows Installer expects quotes around the property value, not around the assignment.
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine: fmt.Sprintf(`msiexec.exe /a "%s" /qn TARGETDIR="%s"`, msi, target),
	}
	return cmd
}
