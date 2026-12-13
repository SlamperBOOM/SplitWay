package windows

import (
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	win "golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

// ExitRouteMetric keeps the exit's default route below every normal default route.
const ExitRouteMetric = 9000

// ExitRoutes is the RouteManager backed by netsh. Routes go to the active store only, so a
// reboot clears anything a crash left behind; recovery removes them earlier (T046, S-4 lesson).
type ExitRoutes struct {
	HasDefault func(int) (bool, error)
	Run        func(args ...string) error // netsh with these arguments
	Index      func(alias string) (int, error)
	// Wait bounds how long AddExitRoute waits for the adapter to reach the IP stack: an exit can
	// report its adapter (by LUID) before Index finds it (lab 2026-11-29, AWG after an upgrade).
	Wait time.Duration
}

// NewExitRoutes returns the real implementation.
func NewExitRoutes() ExitRoutes {
	return ExitRoutes{Run: netsh, HasDefault: hasExitDefault, Index: func(alias string) (int, error) {
		i, err := net.InterfaceByName(alias)
		if err != nil {
			return 0, err
		}
		return i.Index, nil
	}, Wait: 5 * time.Second}
}

var _ RouteManager = ExitRoutes{}

// AddExitRoute adds 0.0.0.0/0 (and ::/0 for an IPv6 exit) on the adapter. The interface is
// addressed by index: aliases such as "OpenVPN Data Channel Offload" contain spaces.
func (r ExitRoutes) AddExitRoute(alias string, ipv6 bool) error {
	idx, err := r.Index(alias)
	for deadline := time.Now().Add(r.Wait); err != nil && time.Now().Before(deadline); idx, err = r.Index(alias) {
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		return fmt.Errorf("exit route: %w", err)
	}
	if err := r.Run(routeArgs("ipv4", "add", "0.0.0.0/0", idx)...); err != nil {
		return fmt.Errorf("exit route ipv4: %w", err)
	}
	if ipv6 {
		if err := r.Run(routeArgs("ipv6", "add", "::/0", idx)...); err != nil {
			cause := fmt.Errorf("exit route ipv6: %w", err)
			if rollback := r.Run(routeArgs("ipv4", "delete", "0.0.0.0/0", idx)...); rollback != nil {
				var check error
				if r.HasDefault != nil {
					var present bool
					present, check = r.HasDefault(idx)
					if !present && check == nil {
						return cause
					}
				}
				return errors.Join(cause, ErrRouteRollback, rollback, check)
			}
			return cause
		}
	}
	return nil
}

// RemoveExitRoute deletes both routes. Best effort: a missing adapter or route already is the
// wanted state, and netsh reports both as errors.
func (r ExitRoutes) RemoveExitRoute(alias string) error {
	idx, err := r.Index(alias)
	if err != nil {
		return nil
	}
	del := r.Run(routeArgs("ipv4", "delete", "0.0.0.0/0", idx)...)
	_ = r.Run(routeArgs("ipv6", "delete", "::/0", idx)...)
	if del != nil && r.HasDefault != nil {
		present, check := r.HasDefault(idx)
		if present || check != nil {
			return errors.Join(ErrRouteRollback, del, check)
		}
	}
	return nil
}

func routeArgs(family, verb, prefix string, idx int) []string {
	a := []string{"interface", family, verb, "route", "prefix=" + prefix, "interface=" + strconv.Itoa(idx)}
	if verb == "add" {
		a = append(a, "metric="+strconv.Itoa(ExitRouteMetric))
	}
	return append(a, "store=active")
}

func netsh(args ...string) error {
	cmd := exec.Command("netsh.exe", args...) // #nosec G204 -- fixed verbs, numeric index, constant prefixes
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: win.CREATE_NO_WINDOW}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("netsh %v: %w: %s", args, err, out)
	}
	return nil
}

// ErrRouteRollback means that teardown must retry cleanup under protection.
var ErrRouteRollback = errors.New("IPv4 exit route rollback unconfirmed")

func hasExitDefault(idx int) (bool, error) {
	rows, err := winipcfg.GetIPForwardTable2(win.AF_INET)
	if err != nil {
		return false, err
	}
	for _, row := range rows {
		if int(row.InterfaceIndex) == idx && row.DestinationPrefix.PrefixLength == 0 && row.Metric == ExitRouteMetric {
			return true, nil
		}
	}
	return false, nil
}
