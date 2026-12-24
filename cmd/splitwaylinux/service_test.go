//go:build (linux && !android) || darwin

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"splitway/internal/platform/linux"
	"splitway/internal/rules"
)

func TestLatencyAfterMissedDeadline(t *testing.T) {
	for _, tc := range []struct {
		name      string
		wait      time.Duration
		wantCalls int
		wantRTT   int64
	}{
		{"paused", 24700 * time.Millisecond, 2, 42},
		{"timeout", 15 * time.Second, 1, 0},
		{"slow peer", 10500 * time.Millisecond, 1, 0},
		{"slow valid", 10500 * time.Millisecond, 1, 32},
		{"cancelled", 25 * time.Second, 1, 0},
		{"repeated", 25 * time.Second, 2, 0},
		{"denied", 25 * time.Second, 1, 0},
		{"no answer", 0, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				v := testDesktop(t)
				p, err := v.ImportProfile(testVLESS, "Latency")
				if err != nil {
					t.Fatal(err)
				}
				parent, cancel := context.WithCancel(t.Context())
				defer cancel()
				v.ctx = parent
				calls := 0
				v.dial = func(_ context.Context) (net.Conn, error) {
					calls++
					if tc.wait != 0 && tc.name != "slow peer" && tc.name != "slow valid" && (calls == 1 || tc.name == "repeated") {
						time.Sleep(tc.wait)
						if tc.name == "cancelled" {
							cancel()
						}
						if tc.name == "denied" {
							return nil, os.ErrPermission
						}
						return nil, context.DeadlineExceeded
					}
					c, peer := net.Pipe()
					go func() {
						defer peer.Close()
						req, err := linux.ReadRequest(bufio.NewReader(peer))
						if err != nil || req.Action != "latency" || len(req.Probes) != 1 {
							t.Error("invalid measurement request")
							return
						}
						if tc.name == "slow peer" || tc.name == "slow valid" {
							time.Sleep(tc.wait)
						}
						if err := json.NewEncoder(peer).Encode(linux.Reply{State: "Measured", Measurements: []int64{tc.wantRTT}}); err != nil {
							t.Error(err)
						}
					}()
					return c, nil
				}
				got, err := v.Latency()
				if err != nil || calls != tc.wantCalls || len(got) != 1 || got[p.ID].RTTMs != tc.wantRTT || got[p.ID].NoAnswer != (tc.wantRTT == 0) {
					t.Fatalf("measurement %v, calls %d, error %v", got, calls, err)
				}
			})
		})
	}
}

func TestSessionHeartbeatAfterPause(t *testing.T) {
	for _, name := range []string{"paused", "unresponsive", "traffic only", "no recovery", "disconnected"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				v := testDesktop(t)
				p, err := v.ImportProfile(testVLESS, "Heartbeat")
				if err != nil {
					t.Fatal(err)
				}
				c, peer := net.Pipe()
				defer peer.Close()
				v.dial = func(context.Context) (net.Conn, error) { return c, nil }
				v.emit = func(event string, _ any) {
					if event == "session.operation" && (name == "paused" || name == "no recovery") {
						time.Sleep(25200 * time.Millisecond)
					}
				}
				done := make(chan attemptResult, 1)
				go func() {
					done <- v.attempt(t.Context(), p.ID, linux.Request{Action: "connect", Link: testVLESS, KillSwitch: true}, nil)
				}()
				if _, err := linux.ReadRequest(bufio.NewReader(peer)); err != nil {
					t.Fatal(err)
				}
				send := func(state string) {
					t.Helper()
					if err := json.NewEncoder(peer).Encode(linux.Reply{State: state}); err != nil {
						t.Fatalf("could not send %s: %v", state, err)
					}
					synctest.Wait()
				}
				send("Connected")
				switch name {
				case "paused":
					time.Sleep(26500 * time.Millisecond)
					send("Connected")
					time.Sleep(15 * time.Second)
					send("Disconnected")
				case "unresponsive":
					time.Sleep(21 * time.Second)
				case "traffic only":
					for i := 0; i < 19; i++ {
						time.Sleep(time.Second)
						send("Traffic")
					}
					time.Sleep(2 * time.Second)
				case "no recovery":
					time.Sleep(36 * time.Second)
				case "disconnected":
					peer.Close()
				}
				synctest.Wait()
				select {
				case got := <-done:
					if !got.ready || (name == "paused" && (got.code != "" || got.keep)) ||
						(name != "paused" && (got.code != "SERVICE_NOT_RUNNING" || !got.keep)) {
						t.Fatalf("unexpected result %+v", got)
					}
				default:
					t.Fatal("dead or idle peer retained the session")
				}
			})
		})
	}
}

// A connected state is published before its settings write completes. Wait
// for the write so test cleanup cannot race the last-profile update.
func waitForRememberedProfile(t *testing.T, v *VPN, id string) {
	t.Helper()
	until := time.Now().Add(4 * time.Second)
	for {
		settings, err := v.GetSettings()
		if err != nil {
			t.Fatal(err)
		}
		if settings.LastProfileID == id {
			return
		}
		if time.Now().After(until) {
			t.Fatal("connected profile was not saved")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestSessionNeedsServiceAcknowledgement(t *testing.T) {
	for _, cancelEarly := range []bool{false, true} {
		l, _ := testLibrary(t)
		profile, err := l.ImportProfile(testVLESS, "")
		if err != nil {
			t.Fatal(err)
		}
		local, peer := net.Pipe()
		defer peer.Close()
		_ = peer.SetDeadline(time.Now().Add(4 * time.Second))
		events := make(chan Operation, 8)
		v := VPN{lib: l, ctx: t.Context(), status: idle(), dial: func(context.Context) (net.Conn, error) { return local, nil }, emit: func(name string, data any) {
			if name == "session.operation" {
				events <- data.(Operation)
			}
		}}
		assertOp := func(kind string, revision uint64) {
			t.Helper()
			select {
			case op := <-events:
				if op.Kind != kind || op.Revision != revision {
					t.Fatalf("unexpected operation %#v", op)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("missing operation")
			}
		}
		if err := v.Connect(profile.ID); err != nil {
			t.Fatal(err)
		}
		assertOp("connect", 1)
		reader := bufio.NewReader(peer)
		req, err := linux.ReadRequest(reader)
		if err != nil || !req.KillSwitch || !restoresProfile(req.Link) || !req.LAN || !req.Stats || req.Mode != rules.Off || v.Status().State != "Connecting" {
			t.Fatal("unexpected request or state")
		}
		if err := v.DeleteProfile(profile.ID); !errors.Is(err, errBusy) {
			t.Fatal("active profile edit")
		}
		if err := v.Connect(profile.ID); !errors.Is(err, errBusy) {
			t.Fatal("duplicate connect")
		}
		next := uint64(2)
		if !cancelEarly {
			if err := json.NewEncoder(peer).Encode(linux.Reply{State: "Connected"}); err != nil {
				t.Fatal(err)
			}
			assertOp("", next)
			next++
			if v.Status().State != "Connected" || v.Status().StartedAt == "" {
				t.Fatal("missing connected state")
			}
			waitForRememberedProfile(t, &v, profile.ID)
		}
		if err := v.Disconnect(); err != nil {
			t.Fatal(err)
		}
		assertOp("disconnect", next)
		if _, err := reader.ReadByte(); err != nil {
			t.Fatal(err)
		}
		if cancelEarly {
			if err := json.NewEncoder(peer).Encode(linux.Reply{State: "Connected"}); err != nil {
				t.Fatal(err)
			}
		}
		if err := json.NewEncoder(peer).Encode(linux.Reply{State: "Disconnected"}); err != nil {
			t.Fatal(err)
		}
		assertOp("", next+1)
		if v.Status().State != "Disconnected" {
			t.Fatal("late ack overwrote disconnect")
		}
	}
}

func TestProtectedStopRequiresConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name, code string
	}{
		{"disconnect", "VERIFY_FAILED"},
		{"firewall", "LINUX_FIREWALL"},
		{"switch", "VERIFY_FAILED"},
		{"switch-closed", "SERVICE_NOT_RUNNING"},
		{"closed", "SERVICE_NOT_RUNNING"},
		{"malformed", "BAD_REQUEST"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lib, _ := testLibrary(t)
			first, err := lib.ImportProfile(strings.Replace(testVLESS, "vpn.example", "192.0.2.1", 1), "First")
			if err != nil {
				t.Fatal(err)
			}
			second, err := lib.ImportProfile(strings.Replace(testVLESS, "vpn.example", "192.0.2.2", 1), "Second")
			if err != nil {
				t.Fatal(err)
			}
			local, peer := net.Pipe()
			defer peer.Close()
			_ = peer.SetDeadline(time.Now().Add(5 * time.Second))
			var calls atomic.Int32
			events := make(chan Operation, 12)
			v := &VPN{lib: lib, ctx: t.Context(), status: idle(), dial: func(context.Context) (net.Conn, error) {
				if calls.Add(1) != 1 {
					return nil, os.ErrPermission
				}
				return local, nil
			}, emit: func(name string, data any) {
				if name == "session.operation" {
					events <- data.(Operation)
				}
			}}
			if err := v.Connect(first.ID); err != nil {
				t.Fatal(err)
			}
			reader := bufio.NewReader(peer)
			if r, err := linux.ReadRequest(reader); err != nil || r.Action != "connect" || !r.KillSwitch {
				t.Fatal("expected a protected connection")
			}
			if err := json.NewEncoder(peer).Encode(linux.Reply{State: "Connected"}); err != nil {
				t.Fatal(err)
			}
			for v.Status().State != "Connected" {
				select {
				case <-events:
				case <-time.After(5 * time.Second):
					t.Fatal("connection not acknowledged")
				}
			}
			waitForRememberedProfile(t, v, first.ID)
			if strings.HasPrefix(tc.name, "switch") {
				if err := v.Connect(second.ID); err != nil {
					t.Fatal(err)
				}
				if r, err := linux.ReadRequest(reader); err != nil || r.Action != "hold" {
					t.Fatal("missing protected switch request")
				}
			} else {
				if err := v.Disconnect(); err != nil {
					t.Fatal(err)
				}
				if b, err := reader.ReadByte(); err != nil || b != 'X' {
					t.Fatal("missing manual stop request")
				}
			}
			reply := linux.Reply{State: "Failed", Code: tc.code}
			if tc.name == "malformed" {
				reply.Code = ""
			}
			if strings.HasSuffix(tc.name, "closed") {
				_ = peer.Close()
			} else if err := json.NewEncoder(peer).Encode(reply); err != nil {
				t.Fatal(err)
			}
			select {
			case <-v.finished:
			case <-time.After(3 * time.Second):
				t.Fatal("unverified stop initiated another connection")
			}
			status := v.Status()
			if calls.Load() != 1 || status.State != "Failed" || status.LastError == nil || status.LastError.Code != tc.code {
				t.Fatalf("unexpected automatic unlock or reconnect: calls=%d status=%s", calls.Load(), status.State)
			}
		})
	}
}

func TestServiceActivation(t *testing.T) {
	var attempts int
	unavailable := true
	v := &VPN{ctx: t.Context(), status: idle(), dial: func(context.Context) (net.Conn, error) {
		if unavailable {
			return nil, os.ErrNotExist
		}
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			var r linux.Request
			if json.NewDecoder(b).Decode(&r) == nil && r.Action == "ping" {
				_ = json.NewEncoder(b).Encode(linux.Reply{State: "Ready"})
			}
		}()
		return a, nil
	}}
	v.desktop.activate = func() error { attempts++; return nil }
	if v.StartService() == nil || attempts != 1 {
		t.Fatal("reported success before authenticated ping")
	}
	v.desktop.activate = func() error { attempts++; unavailable = false; return nil }
	if err := v.StartService(); err != nil {
		t.Fatal(err)
	}
	if v.StartService() != nil || attempts != 2 {
		t.Fatal("activation must be idempotent")
	}
	v.dial = func(context.Context) (net.Conn, error) { return nil, os.ErrPermission }
	if v.StartService() == nil || attempts != 2 {
		t.Fatal("tried to override access denial")
	}
}

func TestPermissionFailure(t *testing.T) {
	l, _ := testLibrary(t)
	p, err := l.ImportProfile(testVLESS, "")
	if err != nil {
		t.Fatal(err)
	}
	failed := make(chan struct{}, 1)
	v := VPN{lib: l, ctx: t.Context(), status: idle(), dial: func(context.Context) (net.Conn, error) { return nil, os.ErrPermission }, emit: func(name string, data any) {
		if name == "session.operation" && data.(Operation).Kind == "" {
			failed <- struct{}{}
		}
	}}
	if link := v.Link(); link.Up || link.Reason != "access" {
		t.Fatal(link)
	}
	if err := v.Connect(p.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-failed:
		if v.Status().State != "Failed" {
			t.Fatal("denied connection accepted")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no failure event")
	}
}
