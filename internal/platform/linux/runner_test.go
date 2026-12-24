package linux

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"splitway/internal/engine"
	"splitway/internal/engine/singbox"
	"splitway/internal/policy"
	"splitway/internal/rules"
)

func TestStartupReadDeadline(t *testing.T) {
	for _, tc := range []struct {
		name  string
		delay time.Duration
		want  error
		calls int
	}{
		{"normal", time.Second, nil, 1},
		{"expired", 10 * time.Second, context.DeadlineExceeded, 1},
		{"interrupted", 179 * time.Second, nil, 2},
		{"repeated", 179 * time.Second, context.DeadlineExceeded, 2},
		{"conflict", 179 * time.Second, errVerification, 1},
		{"cancelled", 179 * time.Second, context.Canceled, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				calls := 0
				err := startupRead(ctx, 10*time.Second, func(attempt context.Context) error {
					calls++
					if calls > 1 && tc.name != "repeated" {
						return nil
					}
					time.Sleep(tc.delay)
					switch tc.name {
					case "conflict":
						return errVerification
					case "cancelled":
						cancel()
					}
					return attempt.Err()
				})
				if calls != tc.calls || !errors.Is(err, tc.want) {
					t.Fatalf("got %v after %d attempts", err, calls)
				}
			})
		})
	}
}

func TestEngineConflicts(t *testing.T) {
	for _, tc := range []struct {
		name, server, prefix string
		mode                 rules.Mode
		allowed              bool
	}{
		{"unlisted", "203.0.113.1", "192.0.2.0/24", rules.Whitelist, true},
		{"already direct", "203.0.113.1", "203.0.113.0/24", rules.Blacklist, true},
		{"relay must stay direct", "203.0.113.1", "203.0.113.0/24", rules.Whitelist, false},
		{"dns must stay protected", "203.0.113.1", "1.1.1.0/24", rules.Blacklist, false},
		{"relay aliases DNS", "1.1.1.1", "", rules.Off, false},
		{"relay aliases TUN", "198.18.0.2", "", rules.Off, false},
		{"loopback", "127.0.0.1", "", rules.Off, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := engine.Exit{ServerIPs: []netip.Addr{netip.MustParseAddr(tc.server)}, DNS: []netip.Addr{singbox.ProxyDNS}}
			plan := policy.Plan{Mode: tc.mode}
			if tc.prefix != "" {
				plan.Prefixes = []netip.Prefix{netip.MustParsePrefix(tc.prefix)}
			}
			if validExit(x, plan, "") != tc.allowed {
				t.Fatal("wrong routing decision")
			}
		})
	}
}

func TestRelayDestinationConflict(t *testing.T) {
	x := engine.Exit{ServerIPs: []netip.Addr{netip.MustParseAddr("203.0.113.1")}, DNS: []netip.Addr{singbox.ProxyDNS}}
	for _, list := range []policy.Plan{
		{Mode: rules.Whitelist, Domains: []string{"relay.example.org"}},
		{Mode: rules.Whitelist, Suffixes: []string{".example.org"}},
	} {
		if validExit(x, list, "Relay.Example.ORG.") {
			t.Fatal("allowed relay hostname to be tunneled")
		}
		if !validExit(x, list, "example.org") {
			t.Fatal("unexpected match for parent domain")
		}
	}
}

func TestGuardRoutingSpace(t *testing.T) {
	for _, tc := range []struct {
		name, rules, routes string
		free                bool
	}{
		{"ordinary host", "0: from all lookup local\n32766: from all lookup main\n", "default via 192.0.2.1 dev eth0 table 254\n", true},
		{"earlier policy", "100: from all to 203.0.113.0/24 lookup 123\n", "", false},
		{"overlapping priority", "0: from all lookup 99\n", "", false},
		{"other TUN", "9000: from all lookup 99\n", "", false},
		{"last affected priority", "9010: from all nop\n", "", false},
		{"reserved table", "1280: from all lookup 2022\n", "", false},
		{"old route", "0: from all lookup local\n", "198.18.0.0/30 dev old table 2022\n", false},
		{"unexpected format", "broken", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if routingSpaceFree(tc.rules, tc.routes, false) != tc.free {
				t.Fatal("wrong routing space check")
			}
		})
	}
	const binding = "8999:\tfrom all oif sw-vpn0 lookup 2322\n"
	const route = "default dev sw-vpn0 table 2322 scope link\n"
	for _, tc := range []struct {
		name, rules, routes string
		free                bool
	}{
		{"own tunnel", binding, route, true},
		{"missing exit rule", "", route, false},
		{"missing exit route", binding, "", false},
		{"other device", binding, "default dev eth0 table 2322\n", false},
		{"duplicate exit rule", binding + binding, route, false},
		{"foreign route", binding, route + "203.0.113.0/24 dev eth0 table 2322\n", false},
		{"occupied policy table", binding, route + "default dev test table 2022\n", false},
		{"occupied policy priority", binding + "9001: from all lookup 99\n", route, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if routingSpaceFree(tc.rules, tc.routes, true) != tc.free || routingSpaceFree(tc.rules, tc.routes, false) {
				t.Fatal("unexpected permission to restart the policy engine")
			}
		})
	}
}

func TestResolvedRoutes(t *testing.T) {
	const domain = "Link 7 (Splitway-Rules): ~."
	const dns = "Link 7 (Splitway-Rules): 198.18.0.2 fdfe:dcba:9876::2"
	for _, tc := range []struct {
		name, domains, servers string
		ok                     bool
	}{
		{"both families", "Global:\nLink 2 (eth0):\n" + domain, dns, true},
		{"missing DNS", domain, "", false},
		{"DNS elsewhere", domain, "Link 2 (eth0): 198.18.0.2", false},
		{"additional server", domain, dns + " 192.168.1.1", false},
		{"competing route", domain + "\nLink 3 (wg0): ~.", dns, false},
		{"more specific domain", domain + "\nLink 3 (eth0): corp.example", dns, false},
		{"wrong DNS", domain, "Link 7 (Splitway-Rules): 192.168.1.1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if (resolvedStage(7, tc.domains, tc.servers) == "") != tc.ok {
				t.Fatal("wrong DNS scope")
			}
		})
	}
}

func TestResolvedStartupStates(t *testing.T) {
	const root = "Link 7 (Splitway-Rules): ~."
	const dns = "Link 7 (Splitway-Rules): 198.18.0.2"
	for _, tc := range []struct {
		name, domains, servers, want string
	}{
		{"link missing", "Global:\nLink 2 (eth0):", "Global:", "resolved-pending"},
		{"domain pending", "Global:", dns, "resolved-pending"},
		{"server pending", root, "Link 7 (Splitway-Rules):", "resolved-pending"},
		{"route elsewhere", "Link 2 (eth0): ~.", "", "resolved-dns"},
		{"foreign domain", root + "\nLink 2 (eth0): ~other.test", dns, "resolved-dns"},
		{"foreign server before root", "", dns + " 10.77.0.2", "resolved-dns"},
		{"unexpected row", root, dns + "\ninvalid", "resolved-dns"},
		{"duplicate row", root, dns + "\n" + dns, "resolved-dns"},
		{"duplicate domain", root + "\n" + root, dns, "resolved-dns"},
		{"empty then ready", root, "Link 7 (Splitway-Rules):\n" + dns, "resolved-dns"},
		{"ready", root, "Link 2 (eth0): 10.77.0.4\n" + dns, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolvedStage(7, tc.domains, tc.servers); got != tc.want {
				t.Fatalf("stage %q, want %q", got, tc.want)
			}
		})
	}
}

func TestVerifiedLifetime(t *testing.T) {
	for _, tc := range []string{"before ready", "cancel", "lost routes", "lost process"} {
		t.Run(tc, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan struct{})
			tick := make(chan time.Time, 1)
			tick <- time.Now()
			verified, ready := 0, 0
			err := monitorEngine(ctx, done, tick, func(context.Context) bool {
				verified++
				if tc == "before ready" {
					close(done)
				}
				return verified == 1
			}, func() {
				ready++
				switch tc {
				case "cancel":
					cancel()
				case "lost process":
					close(done)
				}
			})
			if tc == "before ready" && ready != 0 || tc != "before ready" && ready != 1 {
				t.Fatalf("ready called %d times", ready)
			}
			if tc == "cancel" && err != nil {
				t.Fatal(err)
			}
			if tc != "cancel" && !errors.Is(err, errVerification) {
				t.Fatalf("unexpected result: %v", err)
			}
		})
	}
}

func TestRouteSelection(t *testing.T) {
	relay := netip.MustParseAddr("203.0.113.1")
	x := engine.Exit{ServerIPs: []netip.Addr{relay}, DNS: []netip.Addr{singbox.ProxyDNS}}
	tun := netip.MustParseAddr("198.18.0.1")
	eth := netip.MustParseAddr("192.0.2.2")
	for _, tc := range []string{"ok", "loop", "resolver bypass", "default bypass", "ipv6 bypass", "missing route"} {
		t.Run(tc, func(t *testing.T) {
			ok := routesOK(x, func(dst netip.Addr) netip.Addr {
				switch {
				case tc == "missing route":
					return netip.Addr{}
				case dst.Is6() && tc != "ipv6 bypass":
					return netip.MustParseAddr("fdfe:dcba:9876::1")
				case dst == relay && tc != "loop" || dst == singbox.ProxyDNS && tc == "resolver bypass" ||
					dst.Is6() || dst != singbox.ProxyDNS && tc == "default bypass":
					return eth
				}
				return tun
			})
			if ok != (tc == "ok") {
				t.Fatal("wrong route verdict")
			}
		})
	}
}

func TestCleanupOrphanRoutes(t *testing.T) {
	active := "0: from all lookup 255\n9000: from all lookup 2022 suppress_prefixlength 0\n9002: from all iif Splitway-Rules goto 9010\n9010: from all nop\n32766: from all lookup 254\n"
	after := strings.Replace(active, "Rules goto", "Rules [detached] goto", 1)
	for _, changed := range []string{
		active, after + "9002: from all lookup 99\n", strings.Replace(after, "2022", "2020", 1), "",
		strings.Replace(after, "9010: from all nop\n", "", 1),
		strings.Replace(after, "Splitway-Rules", "Another-TUN", 1),
	} {
		if batch := orphanCleanup(active, changed); batch != "" {
			t.Fatal("cleanup of active, changed or absent routes", batch)
		}
	}
	want := "rule del priority 9000 from all lookup 2022 suppress_prefixlength 0\nrule del priority 9002 from all iif Splitway-Rules goto 9010\nrule del priority 9010 from all nop\n"
	if batch := orphanCleanup(active, after); batch != want {
		t.Fatal(batch)
	}
	if batch := orphanCleanup("", after); batch != "" {
		t.Fatal("no baseline")
	}
}
