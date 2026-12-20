package main

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"splitway/internal/session"
	"splitway/internal/store"
)

func TestNotificationCenterKeepsWindowEvents(t *testing.T) {
	v := &VPN{snap: syncedSnapshot(session.Connecting)}
	v.snap.Settings.DisabledNotifications[store.NotifyConnected] = true
	var received []string
	var payloads []any
	var attempts []notificationKind
	v.notices = notificationCenter{
		snapshot: v.Snapshot,
		system: func(n Note) error {
			attempts = append(attempts, n.kind)
			return errors.New("Windows rejected the notification")
		},
		ui: func(name string, data ...any) {
			received = append(received, name)
			payloads = append(payloads, data...)
		},
	}
	v.OnChange(v.notices.sessionChanged)
	connected := json.RawMessage(`{"state":"Connected"}`)
	failed := json.RawMessage(`{"state":"Failed","error":{"code":"AUTH_FAILED","message":"failed"}}`)
	v.event("session.state", connected)
	v.event("session.state", failed)
	v.change(func(s *Snapshot) { s.Settings.MuteNotifications = true })
	failover := json.RawMessage(`{"from":"p1","to":"p2"}`)
	v.event("session.failover", failover)
	v.notices.releaseChanged()
	v.emitUpdateProgress()
	v.notices.releaseOpened()
	want := []string{"session.state", "session.state", "session.failover", "release.changed", "release.progress", "release.opened"}
	if !reflect.DeepEqual(received, want) || !reflect.DeepEqual(payloads, []any{connected, failed, failover, v.UpdateProgress()}) {
		t.Fatalf("unexpected window events: %v %v", received, payloads)
	}
	if !reflect.DeepEqual(attempts, []notificationKind{noticeFailed}) || v.Snapshot().Status.State != session.Failed {
		t.Fatalf("unexpected attempts %v or lost error state", attempts)
	}
}

func TestNotificationCenterTrayFailure(t *testing.T) {
	s := syncedSnapshot(session.Disconnected)
	var sent []Note
	c := notificationCenter{snapshot: func() Snapshot { return s }, system: func(n Note) error {
		sent = append(sent, n)
		return nil
	}}
	s.Settings.DisabledNotifications[store.NotifyError] = true
	c.trayFailed("Connect", errors.New("failed"))
	s.Settings.DisabledNotifications[store.NotifyError] = false
	s.Settings.MuteNotifications = true
	c.trayFailed("Connect", errors.New("failed"))
	s.Settings.MuteNotifications = false
	c.trayFailed("Connect", errors.New("failed"))
	if len(sent) != 1 || sent[0].Title != "Connect failed" || sent[0].Body != "failed" {
		t.Fatalf("unexpected tray notifications: %+v", sent)
	}
}

func TestNotificationCenterReleaseRetry(t *testing.T) {
	v := &VPN{snap: syncedSnapshot(session.Disconnected)}
	v.snap.Settings.UpdateCheck = "on"
	v.release.offer = offerForVersion("1.0.0", "1.1.0")
	started, resume := make(chan struct{}), make(chan struct{})
	var attempts int
	v.notices = notificationCenter{snapshot: v.Snapshot, system: func(n Note) error {
		attempts++
		if attempts == 1 {
			close(started)
			<-resume
			return errors.New("temporary failure")
		}
		return nil
	}}
	done := make(chan struct{})
	go func() { v.notifyRelease(t.Context()); close(done) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("delivery did not start")
	}
	// Neither the release lock nor the center lock may be held across I/O.
	other := make(chan struct{})
	go func() {
		_ = v.Release()
		v.notifyRelease(t.Context())
		close(other)
	}()
	select {
	case <-other:
	case <-time.After(3 * time.Second):
		close(resume)
		t.Fatal("second publication blocked behind delivery")
	}
	close(resume)
	<-done
	if attempts != 1 {
		t.Fatalf("concurrent delivery: %d attempts", attempts)
	}
	v.notifyRelease(t.Context())
	v.notifyRelease(t.Context())
	if attempts != 2 {
		t.Fatalf("wanted one retry after failure, got %d attempts", attempts)
	}
}

// Taking the preferences snapshot can race with a completed download or a
// dismissed offer. Always use the current milestone at dispatch time.
func TestNotificationCenterLatestOffer(t *testing.T) {
	for _, dismiss := range []bool{false, true} {
		v := &VPN{snap: syncedSnapshot(session.Disconnected)}
		v.snap.Settings.UpdateCheck = "on"
		v.release.offer = offerForVersion("1.0.0", "1.1.0")
		var sent []notificationKind
		v.notices = notificationCenter{
			snapshot: func() Snapshot {
				if dismiss {
					v.release.offer = nil
				} else {
					v.release.download.progress = UpdateProgress{Version: "1.1.0", Phase: updateReady}
				}
				return v.Snapshot()
			},
			system: func(n Note) error {
				sent = append(sent, n.kind)
				return nil
			},
		}
		v.notifyRelease(t.Context())
		if dismiss && len(sent) != 0 || !dismiss && !reflect.DeepEqual(sent, []notificationKind{noticeUpdateReady}) {
			t.Fatalf("dismiss=%v: stale offer sent: %v", dismiss, sent)
		}
	}
}
