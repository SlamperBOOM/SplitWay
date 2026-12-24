//go:build linux && !android

package linux

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

// No shell, external command fragments, user paths or environment overrides.
func SystemFirewall() Firewall {
	// Linux gid_t is a 32-bit unsigned integer.
	gid := uint32(os.Getegid()) // #nosec G115 -- getegid always succeeds and returns gid_t.
	return Firewall{GID: gid, Execute: func(ctx context.Context, input string, args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/usr/sbin/nft", args...) // #nosec G204 -- fixed flags from Firewall, batches passed via stdin.
		cmd.Env = engineEnv()
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.Output()
		// A deadline can expire after the kernel accepted the batch. Keep
		// ordinary nft rejections distinct from an interrupted invocation.
		if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) &&
			(cmd.ProcessState == nil || !cmd.ProcessState.Exited()) {
			return nil, context.DeadlineExceeded
		}
		return out, err
	}}
}
