package linux

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"splitway/internal/engine/singbox"
)

var ErrFirewall = errors.New("LINUX_FIREWALL: Cannot verify SplitWay firewall")
var ErrLocked = errors.New("LINUX_LOCKED: Network locked")

// Arm is called once, after preflight and before spawning the TUN. Release is
// independent of engine lifetime: an unexpected exit must leave the filter up.
type Arm func(context.Context) (func(context.Context) bool, error)

type Firewall struct {
	GID     uint32
	Execute func(context.Context, string, ...string) ([]byte, error)
}

const guardTable = "splitway_guard"

// Use a single nft transaction, no established-flow exemption. Only the
// dedicated system service (uid 0 AND its private gid) can send outside the
// tunnel, for the relay itself or an explicit split routing decision.
func firewallPlan(uid, gid uint32) (string, error) {
	if uid == 0 || gid == 0 || uid == ^uint32(0) || gid == ^uint32(0) {
		return "", ErrFirewall
	}
	return fmt.Sprintf(`create table inet splitway_guard
add chain inet splitway_guard owner_%[1]d { type filter hook output priority 0; policy drop; }
add rule inet splitway_guard owner_%[1]d oifname "lo" accept
add rule inet splitway_guard owner_%[1]d oifname "%[3]s" accept
add rule inet splitway_guard owner_%[1]d meta skuid 0 meta skgid %[2]d accept
`, uid, gid, singbox.TunName), nil
}

type object struct{ Family, Name, Table, Hook, Policy string }
type listing struct {
	Nftables []struct{ Table, Chain *object }
}

// Repeat only an interrupted read. Never extend the caller's deadline or
// retry invalid JSON, a rejected command or a failed ownership check.
func (f Firewall) read(ctx context.Context, args ...string) ([]byte, error) {
	raw, err := f.Execute(ctx, "", args...)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return f.Execute(ctx, "", args...)
	}
	return raw, err
}

func (f Firewall) Active(ctx context.Context) (bool, error) {
	raw, err := f.read(ctx, "-j", "list", "tables")
	var ls listing
	if err != nil || json.Unmarshal(raw, &ls) != nil || ls.Nftables == nil {
		return false, ErrFirewall
	}
	for _, item := range ls.Nftables {
		if table := item.Table; table != nil && table.Family == "inet" && table.Name == guardTable {
			return true, nil
		}
	}
	return false, nil
}

// The chain records the authenticated owner's uid in kernel state. Neither
// restarting the service nor switching desktop users transfers ownership.
func (f Firewall) snapshot(ctx context.Context, uid uint32) ([32]byte, error) {
	raw, err := f.read(ctx, "-j", "-n", "-a", "list", "table", "inet", guardTable)
	var ls listing
	if err != nil || json.Unmarshal(raw, &ls) != nil {
		return [32]byte{}, ErrFirewall
	}
	owner := "owner_" + strconv.FormatUint(uint64(uid), 10)
	for _, item := range ls.Nftables {
		if c := item.Chain; c != nil && c.Family == "inet" && c.Table == guardTable && c.Hook == "output" && c.Policy == "drop" && c.Name == owner && uid != 0 {
			return sha256.Sum256(raw), nil
		}
	}
	return [32]byte{}, ErrLocked
}
func (f Firewall) Lock(ctx context.Context, uid uint32) (func(context.Context) bool, error) {
	plan, err := firewallPlan(uid, f.GID)
	if err != nil {
		return nil, err
	}
	if _, err = f.Execute(ctx, plan, "-f", "-"); err != nil {
		return nil, ErrFirewall
	}
	return f.watch(ctx, uid)
}

func (f Firewall) watch(ctx context.Context, uid uint32) (func(context.Context) bool, error) {
	first, err := f.snapshot(ctx, uid)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) bool { now, err := f.snapshot(ctx, uid); return err == nil && now == first }, nil
}

func (f Firewall) Unlock(ctx context.Context, uid uint32) error {
	original, err := f.snapshot(ctx, uid)
	if err != nil {
		return err
	}
	for attempt := 0; attempt < 2 && ctx.Err() == nil; attempt++ {
		_, err = f.Execute(ctx, "delete table inet "+guardTable+"\n", "-f", "-")
		interrupted := errors.Is(err, context.DeadlineExceeded)
		if ctx.Err() != nil || (err != nil && !interrupted) {
			return ErrFirewall
		}
		active, readErr := f.Active(ctx)
		if readErr != nil || ctx.Err() != nil {
			return ErrFirewall
		}
		if !active {
			return nil
		}
		// Under the service's exclusive session lock, an explicit stop may
		// finish only the same owner's unchanged transaction. Re-read all
		// rules and kernel handles before any second deletion.
		if !interrupted || attempt != 0 {
			return ErrFirewall
		}
		current, readErr := f.snapshot(ctx, uid)
		if readErr != nil {
			return readErr
		}
		if current != original {
			return ErrFirewall
		}
	}
	return ErrFirewall
}
