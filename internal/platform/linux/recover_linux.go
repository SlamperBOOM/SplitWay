//go:build linux && !android

package linux

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"splitway/internal/engine/singbox"
)

// A checkpoint lives in root-only tmpfs. It stores neither a share link nor
// policy contents. Compare the entire reserved rule sequence, never a priority
// range on its own. A foreign rule or a live interface precludes cleanup.
type routeCheckpoint struct {
	Owner  uint32
	Native bool
	Rules  map[string]string
}

func fingerprint(s string) string {
	digest := sha256.Sum256([]byte(s))
	return hex.EncodeToString(digest[:])
}

func (r routeCheckpoint) save(dir string, rules map[string]string) error {
	r.Rules = map[string]string{}
	for family, before := range rules {
		r.Rules[family] = fingerprint(sessionRules(before))
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	part := filepath.Join(dir, "recovery.tmp")
	if err = os.WriteFile(part, data, 0600); err != nil {
		return err
	}
	return os.Rename(part, filepath.Join(dir, "recovery.json"))
}

func (r routeCheckpoint) cleanup(ctx context.Context, family string) error {
	current, err := inspect(ctx, "/usr/sbin/ip", "-N", family, "rule", "show")
	if err != nil {
		return err
	}
	if r.Native {
		expected := exitPriority + ": from all oif " + exitName + " [detached] lookup " + exitTable
		for line := range strings.Lines(current) {
			if strings.Join(strings.Fields(line), " ") == expected {
				if _, err := inspect(ctx, "/usr/sbin/ip", family, "rule", "del", "priority", exitPriority, "oif", exitName, "lookup", exitTable); err != nil {
					return err
				}
				break
			}
		}
	}
	remaining := sessionRules(current)
	if remaining == "" {
		return nil
	}
	const attached = "iif " + singbox.TunName + " goto 9010"
	const detached = "iif " + singbox.TunName + " [detached] goto 9010"
	batch := strings.Replace(remaining, detached, attached, 1)
	if !strings.Contains(remaining, detached) || !strings.Contains(batch, "lookup 2022") ||
		strings.Contains(batch, "[detached]") || fingerprint(batch) != r.Rules[family] {
		return errVerification
	}
	cmd := exec.CommandContext(ctx, "/usr/sbin/ip", family, "-batch", "-") // #nosec G204 -- fixed IP family and stdin only.
	cmd.Env = engineEnv()
	cmd.Stdin = strings.NewReader(batch)
	return cmd.Run()
}

// AcquireRuntime serializes socket activation and the systemd stop helper.
func AcquireRuntime() (*os.File, error) {
	fi, err := os.Lstat(runDir)
	if err != nil || !fi.IsDir() || fi.Mode().Perm()&0077 != 0 {
		return nil, errVerification
	}
	var st unix.Stat_t
	if unix.Lstat(runDir, &st) != nil || st.Uid != 0 {
		return nil, errVerification
	}
	f, err := os.Open(runDir)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// The native exit may still be in use when only the policy engine stops.
func detachedDevices(ctx context.Context, includeExit bool) bool {
	for {
		interfaces, err := net.Interfaces()
		if err != nil {
			return false
		}
		attached := false
		for _, i := range interfaces {
			if i.Name == singbox.TunName || (includeExit && i.Name == exitName) {
				attached = true
				break
			}
		}
		if !attached {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// RecoverRuntime runs before accepting clients and after systemd kills a service
// control group. Re-arm a strict guard for its original owner. Only an explicit
// disconnect/unlock through authenticated IPC can release it.
func RecoverRuntime(parent context.Context) error {
	ctx, cancel := context.WithTimeout(parent, 6*time.Second)
	defer cancel()
	root, err := os.OpenRoot(runDir)
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := os.ReadDir(runDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		suffix, ok := strings.CutPrefix(entry.Name(), "session-")
		if !ok || !entry.IsDir() {
			continue
		}
		if _, err := strconv.ParseUint(suffix, 10, 64); err != nil {
			continue
		}
		dir := filepath.Join(runDir, entry.Name())
		raw, e := root.ReadFile(filepath.Join(entry.Name(), "recovery.json"))
		if os.IsNotExist(e) {
			// An empty directory can remain if startup was interrupted
			// before the first network change.
			_ = os.Remove(dir)
			continue
		}
		var state routeCheckpoint
		if e != nil || len(raw) > 1024 || json.Unmarshal(raw, &state) != nil {
			return errVerification
		}
		if state.Owner != 0 {
			fw := SystemFirewall()
			locked, err := fw.Active(ctx)
			if err != nil {
				return err
			}
			if locked {
				if _, err = fw.Replace(ctx, state.Owner, nil, false); err != nil {
					return err
				}
			}
		}
		if !detachedDevices(ctx, true) {
			return errVerification
		}
		if err := errors.Join(state.cleanup(ctx, "-4"), state.cleanup(ctx, "-6")); err != nil {
			return err
		}
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	return nil
}
