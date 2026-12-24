package linux

import (
	"errors"
	"os"
	"strings"

	"splitway/internal/rules"
)

var ErrApp = errors.New("LINUX_APP: Choose an installed Linux executable under /usr or /opt")

// AppAvailable checks metadata only. The privileged service never opens an
// executable named by the client or treats the path as a command.
func AppAvailable(name string) bool {
	installed := strings.HasPrefix(name, "/usr/") || strings.HasPrefix(name, "/opt/") || strings.HasPrefix(name, "/bin/") || strings.HasPrefix(name, "/sbin/")
	if !rules.IsUnixApp(name) || !installed {
		return false
	}
	if _, err := rules.Normalize(rules.Rule{Kind: rules.App, Value: name}); err != nil {
		return false
	}
	// Reject symlink components, including a symlink introduced after saving.
	// Lstat each component rather than following a target into e.g. /proc.
	for i := 1; i < len(name); i++ {
		if name[i] != '/' {
			continue
		}
		info, err := os.Lstat(name[:i])
		if err != nil || !info.IsDir() {
			return false
		}
	}
	info, err := os.Lstat(name)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0
}
