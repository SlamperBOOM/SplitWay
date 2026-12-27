package main

import (
	"context"
	"testing"

	"splitway/internal/session"
)

func TestConnectionOperation(t *testing.T) {
	for _, state := range []session.State{session.Connecting, session.Connected, session.Reconnecting, session.Failed} {
		v := new(VPN)
		op, ok := v.beginOperation("connect")
		if !ok || v.Operation() != op {
			t.Fatal("missing initial operation")
		}
		v.event("session.state", []byte(`{"state":"Disconnected"}`))
		if v.Operation() != op {
			t.Fatal("profile switch ended connect")
		}
		v.event("session.state", []byte(`{"state":"`+string(state)+`"}`))
		if got := v.Operation(); got.Kind != "" || got.Revision <= op.Revision {
			t.Fatal(state, got)
		}
	}
	v := new(VPN)
	if v.Connect("missing") == nil || v.Operation().Kind != "" {
		t.Fatal("failed command still pending")
	}
	v.beginOperation("connect")
	v.setLink(Link{})
	if v.Operation().Kind != "" {
		t.Fatal("pipe loss")
	}
}

func TestCancelAndLateReply(t *testing.T) {
	v := new(VPN)
	first, _ := v.beginOperation("connect")
	if _, ok := v.beginOperation("connect"); ok {
		t.Fatal("duplicate connect")
	}
	stop, ok := v.beginOperation("disconnect")
	if !ok || stop.Kind != "cancel" {
		t.Fatal(stop)
	}
	if _, ok := v.beginOperation("disconnect"); ok {
		t.Fatal("duplicate stop")
	}
	v.finishOperation(first)
	if v.Operation() != stop {
		t.Fatal("late reply cleared cancel")
	}
	v.setLink(Link{})
	if v.Operation().Kind != "" {
		t.Fatal("service loss")
	}
	retry, ok := v.beginOperation("disconnect")
	if !ok || retry.Revision <= stop.Revision {
		t.Fatal("cannot retry")
	}
	v.finishOperation(stop)
	if v.Operation() != retry {
		t.Fatal("stale stop")
	}
}

func TestCommandTimeout(t *testing.T) {
	v := new(VPN)
	op, _ := v.beginOperation("disconnect")
	refreshed := false
	v.completeCommand(op, context.DeadlineExceeded, func() { refreshed = true })
	if !refreshed || v.Operation().Kind != "" {
		t.Fatal("timeout must refresh and allow retry")
	}
}

func TestTrayDuringDisconnect(t *testing.T) {
	v := &VPN{snap: syncedSnapshot(session.Connected)}
	v.OnChange(func(prev, next Snapshot) {
		if _, ok := capturedNotification(prev, next); ok {
			t.Error("operation alone sent a notification")
		}
	})
	op, _ := v.beginOperation("disconnect")
	check := func(disabled bool) {
		t.Helper()
		for _, item := range v.trayForSnapshot(v.Snapshot()).Items {
			if item.Action == ActDisconnect {
				if item.Disabled != disabled {
					t.Errorf("disconnect disabled=%v", item.Disabled)
				}
				return
			}
		}
		t.Error("missing disconnect")
	}
	check(true)
	v.finishOperation(op)
	check(false)
}
