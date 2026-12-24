//go:build !windows && !android

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"reflect"
	"testing"
	"time"

	"splitway/internal/engine"
	"splitway/internal/platform/linux"
	"splitway/internal/policy"
	"splitway/internal/profile"
	"splitway/internal/rules"
)

const example = "vless://11111111-2222-3333-4444-555555555555@example.org:443?security=tls"

func request(t *testing.T, s *server, req any) (net.Conn, *json.Decoder) {
	t.Helper()
	local, peer := net.Pipe()
	t.Cleanup(func() { _ = local.Close() })
	_ = local.SetDeadline(time.Now().Add(3 * time.Second))
	go s.serve(t.Context(), peer, 1000)
	if err := json.NewEncoder(local).Encode(req); err != nil {
		t.Fatal(err)
	}
	return local, json.NewDecoder(local)
}

func receive(t *testing.T, d *json.Decoder, want linux.Reply) {
	t.Helper()
	var reply linux.Reply
	if err := d.Decode(&reply); err != nil || !reflect.DeepEqual(reply, want) {
		t.Fatalf("unexpected reply %+v (%v), want %+v", reply, err, want)
	}
}

func TestRefuseUntrustedCommands(t *testing.T) {
	s := new(server)
	for _, tc := range []struct {
		req  any
		code string
	}{
		{map[string]string{"action": "ping", "path": "/tmp/engine"}, "BAD_REQUEST"},
		{linux.Request{Action: "disconnect"}, "BAD_REQUEST"},
		{linux.Request{Action: "connect", Link: "bad"}, "PROFILE_INVALID"},
		{linux.Request{Action: "connect", Link: example, Mode: "unknown"}, "RULE_INVALID"},
	} {
		_, r := request(t, s, tc.req)
		receive(t, r, linux.Reply{State: "Failed", Code: tc.code})
	}
}

func TestLifetimeAndIsolation(t *testing.T) {
	stopped := make(chan struct{})
	s := &server{guard: new(testGuard), run: func(ctx context.Context, p profile.Profile, secret engine.Secrets, plan policy.Plan, _ linux.Arm, ctl linux.Control) error {
		if p.Protocol != profile.VLESS || secret[profile.SecretUUID] == "" || plan.Mode != rules.Off {
			return errors.New("bad input")
		}
		ctl.Ready()
		<-ctx.Done()
		close(stopped)
		return ctx.Err()
	}}
	req := linux.Request{Action: "connect", Link: example, Mode: rules.Off}
	c, r := request(t, s, req)
	receive(t, r, linux.Reply{State: "Connected"})
	_, r2 := request(t, s, req)
	receive(t, r2, linux.Reply{State: "Failed", Code: "LINUX_IN_USE"})
	_, ping := request(t, s, linux.Request{Action: "ping"})
	receive(t, ping, linux.Reply{State: "Ready"})
	_ = c.Close()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("tunnel survived lost client")
	}
}

func TestStopAndFailure(t *testing.T) {
	for _, tc := range []struct {
		ready, stop bool
		want        linux.Reply
	}{
		{false, false, linux.Reply{State: "Failed", Code: "ENGINE_START_FAILED"}},
		{true, false, linux.Reply{State: "Failed", Code: "VERIFY_FAILED"}},
		{true, true, linux.Reply{State: "Disconnected"}},
	} {
		s := &server{guard: new(testGuard), run: func(ctx context.Context, _ profile.Profile, _ engine.Secrets, _ policy.Plan, _ linux.Arm, ctl linux.Control) error {
			if tc.ready {
				ctl.Ready()
			}
			if tc.stop {
				<-ctx.Done()
			}
			return errors.New(example)
		}}
		c, r := request(t, s, linux.Request{Action: "connect", Link: example, Mode: rules.Off})
		if tc.ready {
			receive(t, r, linux.Reply{State: "Connected"})
		}
		if tc.stop {
			if _, err := c.Write([]byte("X")); err != nil {
				t.Fatal(err)
			}
		}
		receive(t, r, tc.want)
	}
}

type testGuard struct {
	active   bool
	releases int
}

func (g *testGuard) Active(context.Context) (bool, error) { return g.active, nil }
func (g *testGuard) Lock(_ context.Context, uid uint32) (func(context.Context) bool, error) {
	if uid != 1000 || g.active {
		return nil, linux.ErrLocked
	}
	g.active = true
	return func(context.Context) bool { return true }, nil
}
func (g *testGuard) Unlock(_ context.Context, uid uint32) error {
	if uid != 1000 || !g.active {
		return linux.ErrLocked
	}
	g.active = false
	g.releases++
	return nil
}

func TestKillSwitchRequiresExplicitRelease(t *testing.T) {
	for _, scenario := range []string{"manual", "loss", "engine", "malformed", "no-protection", "cleanup", "cleanup-reload"} {
		t.Run(scenario, func(t *testing.T) {
			g := new(testGuard)
			s := &server{guard: g, run: func(ctx context.Context, _ profile.Profile, _ engine.Secrets, _ policy.Plan, arm linux.Arm, ctl linux.Control) error {
				if arm != nil {
					if _, err := arm(ctx); err != nil {
						return err
					}
				}
				ctl.Ready()
				if scenario != "engine" {
					<-ctx.Done()
				}
				if scenario == "cleanup" || scenario == "cleanup-reload" {
					return linux.ErrRouteCleanup
				}
				return errors.New("stopped")
			}}
			c, r := request(t, s, linux.Request{Action: "connect", Link: example, Mode: rules.Off, KillSwitch: scenario != "no-protection"})
			receive(t, r, linux.Reply{State: "Connected"})
			if scenario != "engine" {
				_, attempt := request(t, s, linux.Request{Action: "unlock"})
				receive(t, attempt, linux.Reply{State: "Failed", Code: "LINUX_IN_USE"})
			}
			switch scenario {
			case "manual":
				_, _ = c.Write([]byte("X"))
				receive(t, r, linux.Reply{State: "Disconnected"})
			case "cleanup", "cleanup-reload":
				command := "X"
				if scenario == "cleanup-reload" {
					command = "{\"action\":\"hold\"}\n"
				}
				_, _ = c.Write([]byte(command))
				receive(t, r, linux.Reply{State: "Failed", Code: "VERIFY_FAILED"})
			case "loss", "no-protection":
				_ = c.Close()
			case "malformed":
				_, _ = c.Write([]byte("?"))
				receive(t, r, linux.Reply{State: "Failed", Code: "VERIFY_FAILED"})
			case "engine":
				receive(t, r, linux.Reply{State: "Failed", Code: "VERIFY_FAILED"})
			}
			deadline := time.Now().Add(time.Second)
			for s.busy.Load() && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if s.busy.Load() {
				t.Fatal("did not release session")
			}
			want := scenario != "manual" && scenario != "no-protection"
			_, ping := request(t, s, linux.Request{Action: "ping"})
			receive(t, ping, linux.Reply{State: "Ready", Blocked: want})
			if want {
				_, retry := request(t, s, linux.Request{Action: "connect", Link: example, Mode: rules.Off})
				receive(t, retry, linux.Reply{State: "Failed", Code: "LINUX_LOCKED"})
				_, release := request(t, s, linux.Request{Action: "unlock"})
				receive(t, release, linux.Reply{State: "Ready"})
			}
		})
	}
}

func (g *testGuard) Replace(_ context.Context, uid uint32, _ []netip.Prefix, _ bool) (func(context.Context) bool, error) {
	if uid != 1000 || !g.active {
		return nil, linux.ErrLocked
	}
	return func(context.Context) bool { return true }, nil
}
