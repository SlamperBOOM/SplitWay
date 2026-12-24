//go:build linux && !android

package linux

import (
	"golang.org/x/sys/unix"

	"splitway/internal/policy"
)

// sing-box needs to read /proc/<pid>/exe and traverse /proc/<pid>/fd across
// UIDs. Verify both capabilities before declaring an app policy available.
func canIdentifyProcesses() bool {
	h := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	if err := unix.Capget(&h, &data[0]); err != nil {
		return false
	}
	const mask = 1<<unix.CAP_SYS_PTRACE | 1<<unix.CAP_DAC_READ_SEARCH
	return data[0].Effective&mask == mask
}

// ApplicationsAvailable also runs while connected, so that uninstalling
// a selected application cannot silently weaken a policy.
func ApplicationsAvailable(plan policy.Plan) bool {
	if len(plan.Apps) == 0 {
		return true
	}
	for _, app := range plan.Apps {
		if !AppAvailable(app) {
			return false
		}
	}
	return canIdentifyProcesses()
}
