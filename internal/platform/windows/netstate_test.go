package windows

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestExitRoutesCommands(t *testing.T) {
	var cmds []string
	r := ExitRoutes{
		Run:   func(args ...string) error { cmds = append(cmds, strings.Join(args, " ")); return nil },
		Index: func(alias string) (int, error) { return map[string]int{"cvpn-awg": 17}[alias], nil },
	}
	if err := r.AddExitRoute("cvpn-awg", true); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"interface ipv4 add route prefix=0.0.0.0/0 interface=17 metric=9000 store=active",
		"interface ipv6 add route prefix=::/0 interface=17 metric=9000 store=active",
	}
	if strings.Join(cmds, "\n") != strings.Join(want, "\n") {
		t.Fatalf("add:\n%s", strings.Join(cmds, "\n"))
	}
	cmds = nil
	if err := r.AddExitRoute("cvpn-awg", false); err != nil || len(cmds) != 1 {
		t.Fatalf("IPv4-only exit: %v %v", cmds, err)
	}
	cmds = nil
	if err := r.RemoveExitRoute("cvpn-awg"); err != nil {
		t.Fatal(err)
	}
	if len(cmds) != 2 || !strings.Contains(cmds[0], "ipv4 delete route prefix=0.0.0.0/0 interface=17") || !strings.Contains(cmds[1], "ipv6 delete route prefix=::/0 interface=17") {
		t.Fatalf("remove: %v", cmds)
	}
}

func TestExitRoutesErrors(t *testing.T) {
	gone := ExitRoutes{
		Run:   func(...string) error { return errors.New("Element not found.") },
		Index: func(string) (int, error) { return 0, errors.New("no such interface") },
	}
	if err := gone.AddExitRoute("x", false); err == nil {
		t.Error("adding a route to a missing adapter succeeded")
	}
	// Removing is best effort: a vanished adapter or route is already the wanted state.
	if err := gone.RemoveExitRoute("x"); err != nil {
		t.Errorf("remove on missing adapter: %v", err)
	}
	failing := ExitRoutes{Run: func(...string) error { return errors.New("boom") }, Index: func(string) (int, error) { return 3, nil }}
	if err := failing.AddExitRoute("x", false); err == nil {
		t.Error("netsh failure hidden")
	}
}

// An adapter that reaches the IP stack a moment after the exit reports it gets its route.
func TestExitRoutesWaitForAdapter(t *testing.T) {
	calls := 0
	late := ExitRoutes{
		Run: func(...string) error { return nil },
		Index: func(string) (int, error) {
			if calls++; calls < 3 {
				return 0, errors.New("no such network interface")
			}
			return 9, nil
		},
		Wait: 5 * time.Second,
	}
	if err := late.AddExitRoute("cvpn-awg", false); err != nil || calls != 3 {
		t.Fatalf("err %v after %d lookups", err, calls)
	}
}

func TestExitRouteRollsBackPartialInstall(t *testing.T) {
	for _, fail := range []bool{true, false} {
		var deleted bool
		r := ExitRoutes{Index: func(string) (int, error) { return 9, nil }, Run: func(args ...string) error {
			if args[1] == "ipv6" {
				return errors.New("IPv6 failed")
			}
			if args[2] == "delete" {
				deleted = true
				if fail {
					return errors.New("delete denied")
				}
			}
			return nil
		}}
		err := r.AddExitRoute("vpn", true)
		if !deleted || err == nil || strings.Contains(err.Error(), "delete denied") != fail {
			t.Fatalf("deleted=%t err=%v", deleted, err)
		}
	}
}

func TestRouteRollbackChecksResidual(t *testing.T) {
	for _, present := range []bool{false, true} {
		r := ExitRoutes{Index: func(string) (int, error) { return 9, nil }, Run: func(args ...string) error {
			if args[1] == "ipv6" || args[2] == "delete" {
				return errors.New("netsh error")
			}
			return nil
		}, HasDefault: func(idx int) (bool, error) {
			if idx != 9 {
				t.Fatal(idx)
			}
			return present, nil
		}}
		err := r.AddExitRoute("vpn", true)
		if errors.Is(err, ErrRouteRollback) != present {
			t.Fatal(err)
		}
		if err := r.RemoveExitRoute("vpn"); errors.Is(err, ErrRouteRollback) != present {
			t.Errorf("residual=%t, retry=%v", present, err)
		}
	}
}
