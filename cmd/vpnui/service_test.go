package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	win "golang.org/x/sys/windows"

	"splitway/internal/ipc"
	"splitway/internal/session"
)

func TestReason(t *testing.T) {
	cases := map[error]string{
		fmt.Errorf("open pipe: %w", win.ERROR_FILE_NOT_FOUND): "SERVICE_NOT_RUNNING",
		context.DeadlineExceeded:                              "SERVICE_NOT_RUNNING",
		fmt.Errorf("open pipe: %w", win.ERROR_ACCESS_DENIED):  ipc.CodeInsufficientRights,
		errors.New("BAD_REQUEST: incompatible protocol"):      "BAD_REQUEST: incompatible protocol",
	}
	for err, want := range cases {
		if got := reason(err); got != want {
			t.Errorf("reason(%v) = %q, want %q", err, got, want)
		}
	}
}

func TestSnapshotFollowsStateEvents(t *testing.T) {
	v := &VPN{}
	var calls []Snapshot
	v.OnChange(func(_, next Snapshot) { calls = append(calls, next) })

	v.event("session.state", json.RawMessage(`{"state":"Connecting","profileId":"p1","attempt":0}`))
	if len(calls) != 1 || calls[0].Status.State != session.Connecting || calls[0].Status.ProfileID != "p1" {
		t.Fatalf("after session.state: %d calls, %+v", len(calls), v.Snapshot().Status)
	}
	// The same state again and traffic counters change nothing a listener cares about.
	v.event("session.state", json.RawMessage(`{"state":"Connecting","profileId":"p1","attempt":0}`))
	v.event("session.traffic", json.RawMessage(`{"bytesUp":10,"bytesDown":20}`))
	if len(calls) != 1 {
		t.Fatalf("listener called %d times, want once", len(calls))
	}
	if s := v.Snapshot().Status; s.BytesUp != 10 || s.BytesDown != 20 {
		t.Fatalf("traffic not kept: %+v", s)
	}
	v.event("session.state", json.RawMessage(`{"state":"Failed","profileId":"p1","attempt":3,"error":{"code":"AUTH_FAILED","message":"bad password"}}`))
	if s := v.Snapshot().Status; len(calls) != 2 || s.State != session.Failed || s.LastError == nil || s.LastError.Code != "AUTH_FAILED" || s.BytesDown != 0 {
		t.Fatalf("after Failed: %d calls, %+v", len(calls), s)
	}
	v.event("session.state", json.RawMessage(`not json`))
	if len(calls) != 2 {
		t.Fatal("a broken event called the listener")
	}
}

// T142: while the GUI starts the service, the down link says so for up to 30 s; a failed start
// or the deadline brings back the plain down link (and with it the Start service button).
func TestStartingLink(t *testing.T) {
	v := &VPN{}
	now := time.Now()
	if l := v.downLink("SERVICE_NOT_RUNNING", now); l.Starting {
		t.Fatal("starting before any start")
	}
	if err := v.startService(func() error { return nil }, now); err != nil {
		t.Fatal(err)
	}
	if l := v.Snapshot().Link; !l.Starting || l.Up {
		t.Fatalf("after start: %+v", l)
	}
	if l := v.downLink("SERVICE_NOT_RUNNING", now.Add(29*time.Second)); !l.Starting {
		t.Fatal("starting dropped before 30 s")
	}
	if l := v.downLink("SERVICE_NOT_RUNNING", now.Add(31*time.Second)); l.Starting {
		t.Fatal("still starting after 30 s")
	}
	if err := v.startService(func() error { return errors.New("access denied") }, now); err == nil {
		t.Fatal("start error lost")
	}
	if l := v.Snapshot().Link; l.Starting {
		t.Fatalf("failed start left starting on: %+v", l)
	}
}

func TestCallWithoutService(t *testing.T) {
	v := &VPN{}
	if _, err := v.ListProfiles(); err == nil || !strings.HasPrefix(err.Error(), "SERVICE_NOT_RUNNING") {
		t.Fatalf("err = %v", err)
	}
}

func TestRejectsUnknownServiceBeforeHello(t *testing.T) {
	for _, tc := range []struct {
		name string
		pid  uint32
		err  error
	}{
		{"mismatch", win.GetCurrentProcessId() + 1, nil},
		{"stopped", 0, nil},
		{"SCM unavailable", win.GetCurrentProcessId(), win.ERROR_ACCESS_DENIED},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := &VPN{pipe: fmt.Sprintf(`\\.\pipe\Splitway-verify-%d`, time.Now().UnixNano())}
			l, err := ipc.Listen(v.pipe)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			received := make(chan int, 1)
			accepted := make(chan struct{})
			go func() {
				c, err := l.Accept()
				close(accepted)
				if err != nil {
					received <- -1
					return
				}
				defer c.Close()
				n, _ := c.Read(make([]byte, 1))
				received <- n
			}()
			c, err := v.dialService(t.Context(), func() (uint32, error) {
				select {
				case <-accepted:
				case <-time.After(2 * time.Second):
					t.Fatal("service did not accept")
				}
				return tc.pid, tc.err
			})
			if err == nil || c != nil {
				t.Fatal("unverified service accepted")
			}
			select {
			case n := <-received:
				if n != 0 {
					t.Fatalf("unverified pipe received %d bytes, want EOF before hello", n)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("unverified connection not closed")
			}
		})
	}
}
