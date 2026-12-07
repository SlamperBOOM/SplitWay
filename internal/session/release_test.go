package session

import (
	"context"
	"slices"
	"testing"
	"time"

	"customvpnclient/internal/engine/fakeadapter"
)

// releasing is a fake engine that keeps something between reconnect attempts (003 US13, the
// OpenVPN adapter) and records when the manager releases it.
type releasing struct {
	*fakeadapter.Adapter
	e       *env
	profile string
}

func (r releasing) Release(context.Context) error {
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	r.e.released = append(r.e.released, r.profile)
	return nil
}

func newReleaseEnv(t *testing.T, modes map[string]string) *env {
	t.Helper()
	e := newEnv(t, modes, true)
	e.release = true
	return e
}

func (e *env) releases() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.released)
}

func (e *env) wantReleased(t *testing.T, want ...string) {
	t.Helper()
	if got := e.releases(); !slices.Equal(got, want) {
		t.Fatalf("released %v, want %v; history %s", got, want, e.history())
	}
}

// A user disconnect releases the engine once, after it stopped.
func TestReleaseOnDisconnect(t *testing.T) {
	e := newReleaseEnv(t, map[string]string{"p": "start-ok"})
	_ = e.m.Connect("p")
	e.waitState(t, Connected)
	e.wantReleased(t)
	_ = e.m.Disconnect()
	e.wantReleased(t, "p")
}

// A failed first connect and a rejected password release it too.
func TestReleaseOnFailure(t *testing.T) {
	e := newReleaseEnv(t, map[string]string{"p": "fail-auth"})
	_ = e.m.Connect("p")
	e.waitHistory(t, "Connecting,Failed,Disconnected")
	e.wantReleased(t, "p")

	e = newReleaseEnv(t, map[string]string{"p": "start-ok"})
	_ = e.m.Connect("p")
	e.waitState(t, Connected)
	e.setMode("p", "fail-auth")
	e.dp.Stop()
	e.waitHistory(t, "Reconnecting,Failed,Disconnected")
	e.wantReleased(t, "p")
}

// Reconnect attempts keep what the engine left; cancelling the reconnect releases it.
func TestNoReleaseBetweenAttempts(t *testing.T) {
	e := newReleaseEnv(t, map[string]string{"p": "start-ok"})
	e.dropAndFail(t, "p")
	e.waitAttempt(t, 3)
	e.wantReleased(t)
	_ = e.m.CancelReconnect()
	e.wantReleased(t, "p")

	// A drop that reconnects at once releases nothing either.
	e = newReleaseEnv(t, map[string]string{"p": "start-ok"})
	_ = e.m.Connect("p")
	e.waitState(t, Connected)
	e.dp.Stop()
	e.waitHistory(t, "Connected,Reconnecting,Connected")
	e.wantReleased(t)
}

// Connecting another profile ends the first session: its engine is released before the new one.
func TestReleaseOnSwitch(t *testing.T) {
	e := newReleaseEnv(t, map[string]string{"p": "start-ok", "q": "start-ok"})
	_ = e.m.Connect("p")
	e.waitState(t, Connected)
	_ = e.m.Connect("q")
	e.wantReleased(t, "p")
	e.waitState(t, Connected)
	_ = e.m.Disconnect()
	e.wantReleased(t, "p", "q")
}

// Failover releases the old profile's engine once; the backup's goes when the session ends.
func TestReleaseOnFailover(t *testing.T) {
	e := newReleaseEnv(t, map[string]string{"p": "start-ok", "b": "start-ok"})
	e.backups = map[string]string{"p": "b"}
	e.dropAndFail(t, "p")
	for deadline := time.Now().Add(6 * time.Second); e.m.Status().ProfileID != "b" || e.m.Status().State != Connected; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no failover: %+v history %s", e.m.Status(), e.history())
		}
	}
	e.wantReleased(t, "p")
	_ = e.m.Disconnect()
	e.wantReleased(t, "p", "b")
}
