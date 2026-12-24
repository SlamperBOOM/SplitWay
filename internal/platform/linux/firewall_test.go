package linux

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestFirewallPlan(t *testing.T) {
	for _, tc := range [][2]uint32{{0, 997}, {1000, 0}, {^uint32(0), 100}} {
		if _, err := firewallPlan(tc[0], tc[1]); err == nil {
			t.Fatal("unsafe credentials")
		}
	}
	plan, err := firewallPlan(1000, 997)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"create table inet splitway_guard", "owner_1000", "hook output", "policy drop", "oifname \"lo\" accept", "oifname \"Splitway-Rules\" accept", "meta skuid 0 meta skgid 997 accept"} {
		if !strings.Contains(plan, part) {
			t.Errorf("missing %s", part)
		}
	}
	if strings.Contains(plan, "established") || strings.Contains(plan, "flush") || strings.Count(plan, " accept") != 3 {
		t.Fatal("unexpected physical route exemption")
	}
}

func TestFirewallInterruptedRelease(t *testing.T) {
	const ours = `{"nftables":[{"table":{"family":"inet","name":"splitway_guard","handle":17}},{"chain":{"family":"inet","table":"splitway_guard","name":"owner_1000","hook":"output","policy":"drop"}}]}`
	const empty = `{"nftables":[]}`
	for _, tc := range []struct {
		name        string
		wantDeletes int
		want        error
	}{
		{"owner read delayed", 1, nil},
		{"confirmation delayed", 1, nil},
		{"already committed", 1, nil},
		{"unchanged", 2, nil},
		{"different owner", 1, ErrLocked},
		{"different handle", 1, ErrFirewall},
		{"malformed reply", 1, ErrFirewall},
		{"read always delayed", 0, ErrFirewall},
		{"write always delayed", 2, ErrFirewall},
		{"write rejected", 1, ErrFirewall},
		{"cancelled", 1, ErrFirewall},
		{"still active", 1, ErrFirewall},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			deletes, reads, confirmations := 0, 0, 0
			table := ours
			f := Firewall{GID: 997, Execute: func(_ context.Context, input string, args ...string) ([]byte, error) {
				if input == "" {
					reads++
					if reads > 5 {
						t.Fatal("unbounded reads")
					}
					if args[len(args)-1] == "tables" {
						confirmations++
						if tc.name == "confirmation delayed" && confirmations == 1 {
							return nil, context.DeadlineExceeded
						}
					}
					if (tc.name == "owner read delayed" && reads == 1) || tc.name == "read always delayed" {
						return nil, context.DeadlineExceeded
					}
					return []byte(table), nil
				}
				if input != "delete table inet splitway_guard\n" {
					t.Fatal("unexpected mutation")
				}
				deletes++
				switch tc.name {
				case "already committed":
					table = empty
				case "unchanged":
					if deletes == 2 {
						table = empty
						return nil, nil
					}
				case "different owner":
					table = strings.Replace(ours, "owner_1000", "owner_1001", 1)
				case "different handle":
					table = strings.Replace(ours, "17", "18", 1)
				case "malformed reply":
					table = "invalid"
				case "write always delayed":
					return nil, context.DeadlineExceeded
				case "write rejected":
					return nil, errors.New("nft rejected")
				case "cancelled":
					cancel()
				case "still active":
					return nil, nil
				default:
					table = empty
					return nil, nil
				}
				return nil, context.DeadlineExceeded
			}}
			err := f.Unlock(ctx, 1000)
			if !errors.Is(err, tc.want) || deletes != tc.wantDeletes || (err == nil && (table != empty || confirmations == 0)) {
				t.Fatalf("release returned %v after %d deletes, %d reads", err, deletes, reads)
			}
		})
	}
}
func TestFirewallReleaseOnlyOwnedTable(t *testing.T) {
	for _, owner := range []string{"owner_1001", "foreign", "owner_1000"} {
		changed := false
		f := Firewall{GID: 997, Execute: func(_ context.Context, input string, args ...string) ([]byte, error) {
			if input != "" {
				changed = true
				if input != "delete table inet splitway_guard\n" {
					t.Fatal("unsafe command")
				}
				return nil, nil
			}
			if changed {
				return []byte(`{"nftables":[]}`), nil
			}
			return []byte(`{"nftables":[{"table":{"family":"inet","name":"splitway_guard"}},{"chain":{"family":"inet","table":"splitway_guard","name":"` + owner + `","hook":"output","policy":"drop"}}]}`), nil
		}}
		err := f.Unlock(t.Context(), 1000)
		if (err == nil) != (owner == "owner_1000") || changed != (owner == "owner_1000") {
			t.Fatalf("owner %q err %v changed %v", owner, err, changed)
		}
	}
}
