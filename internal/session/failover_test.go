package session

import (
	"context"
	"errors"
	"splitway/internal/engine"
	"splitway/internal/profile"
	"sync/atomic"
	"testing"
	"time"
)

func (e *env) failovers() []FailoverEvent {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []FailoverEvent
	for _, ev := range e.events {
		if f, ok := ev.(FailoverEvent); ok {
			out = append(out, f)
		}
	}
	return out
}

func (e *env) warnings(code string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, ev := range e.events {
		if w, ok := ev.(ErrorInfo); ok && w.Code == code {
			n++
		}
	}
	return n
}

func (e *env) waitAttempt(t *testing.T, n int) {
	t.Helper()
	for deadline := time.Now().Add(6 * time.Second); e.m.Status().Attempt < n; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("attempt %d not reached: %+v history %s", n, e.m.Status(), e.history())
		}
	}
}

// dropAndFail connects p, then makes every later attempt of p fail and drops the session.
func (e *env) dropAndFail(t *testing.T, ids ...string) {
	t.Helper()
	_ = e.m.Connect("p")
	e.waitState(t, Connected)
	for _, id := range ids {
		e.setMode(id, "down")
	}
	e.dp.Stop()
}

// Without a backup the v1 retries go on with the same profile (FR-023 of 001).
func TestNoBackupKeepsRetrying(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok", "b": "start-ok"}, true)
	e.dropAndFail(t, "p")
	e.waitAttempt(t, 5)
	if s := e.m.Status(); s.ProfileID != "p" || s.State != Reconnecting {
		t.Fatalf("status %+v", s)
	}
	if len(e.failovers()) != 0 {
		t.Fatal("failover without a backup")
	}
}

// With a backup, the third failed attempt in a row switches to it; the kill switch stays on.
func TestFailoverToBackup(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok", "b": "start-ok"}, true)
	e.backups = map[string]string{"p": "b"}
	e.dropAndFail(t, "p")
	for deadline := time.Now().Add(6 * time.Second); e.m.Status().ProfileID != "b" || e.m.Status().State != Connected; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no failover: %+v history %s", e.m.Status(), e.history())
		}
	}
	if fs := e.failovers(); len(fs) != 1 || fs[0] != (FailoverEvent{From: "p", To: "b"}) {
		t.Fatalf("failover events %+v", fs)
	}
	e.filters.RemoveAll() //nolint:errcheck // count before this call is what matters
	if e.filters.Removes != 1 {
		t.Fatalf("kill switch filters removed %d times during the switch", e.filters.Removes-1)
	}
	e.mu.Lock()
	engines := len(e.adapters)
	e.mu.Unlock()
	// 1 first connect + 3 failed attempts of p + 1 connect of b
	if engines != 5 {
		t.Fatalf("engine starts %d, want 5: the switch must come after exactly 3 failed attempts", engines)
	}
}

// A cycle p -> b -> p switches once, then keeps retrying b with the growing back-off.
func TestFailoverCycleStops(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok", "b": "start-ok"}, true)
	e.backups = map[string]string{"p": "b", "b": "p"}
	e.dropAndFail(t, "p", "b")
	e.waitAttempt(t, 10)
	if s := e.m.Status(); s.ProfileID != "b" || s.State != Reconnecting {
		t.Fatalf("status %+v", s)
	}
	if fs := e.failovers(); len(fs) != 1 {
		t.Fatalf("failover events %+v, want one", fs)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := 1; i < len(e.pauses); i++ {
		if e.pauses[i] < e.pauses[i-1] {
			t.Fatalf("back-off went down after the switch: %v", e.pauses)
		}
	}
}

// A backup that no longer exists is ignored and reported once.
func TestFailoverMissingBackup(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok"}, true)
	e.backups = map[string]string{"p": "gone"}
	e.dropAndFail(t, "p")
	e.waitAttempt(t, 7)
	if s := e.m.Status(); s.ProfileID != "p" {
		t.Fatalf("status %+v", s)
	}
	if len(e.failovers()) != 0 {
		t.Fatal("failover to a missing profile")
	}
	if n := e.warnings(CodeFailoverMissing); n != 1 {
		t.Fatalf("%d warnings about the missing backup, want 1", n)
	}
}

// A successful connect starts a new outage: the backup's own backup is tried again later.
func TestFailoverResetsAfterConnect(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok", "b": "start-ok"}, true)
	e.backups = map[string]string{"p": "b", "b": "p"}
	e.dropAndFail(t, "p")
	for deadline := time.Now().Add(6 * time.Second); e.m.Status().ProfileID != "b" || e.m.Status().State != Connected; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no failover: %+v", e.m.Status())
		}
	}
	e.setMode("p", "start-ok")
	e.setMode("b", "down")
	e.dp.Stop()
	for deadline := time.Now().Add(6 * time.Second); e.m.Status().ProfileID != "p" || e.m.Status().State != Connected; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no failover back: %+v history %s", e.m.Status(), e.history())
		}
	}
}

type proxyAdapter struct{ engine.Adapter }

func (a proxyAdapter) Start(ctx context.Context) (engine.Exit, error) {
	x, err := a.Adapter.Start(ctx)
	x.Interface = ""
	x.Outbound = []byte(`{"tag":"vpn","type":"direct"}`)
	return x, err
}

func TestProxyHealthThresholdAndFailover(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok", "spare": "start-ok"}, true)
	e.backups = map[string]string{"p": "spare"}
	factory := e.m.d.Engine
	e.m.d.Engine = func(p profile.Profile) (Engine, error) {
		eng, err := factory(p)
		if p.ID == "p" {
			eng.Adapter = proxyAdapter{eng.Adapter}
		}
		return eng, err
	}
	var calls atomic.Int32
	e.m.d.HealthEvery = 20 * time.Millisecond
	e.m.d.CheckProxy = func(context.Context, engine.Exit) error {
		n := calls.Add(1)
		if n == 3 {
			return nil
		} // two failures then success reset the streak
		return errors.New("unavailable")
	}
	e.m.d.Verify = func(_ context.Context, x engine.Exit) error {
		if len(x.Outbound) != 0 && calls.Load() > 0 {
			return errors.New("still down")
		}
		return nil
	}
	if err := e.m.Connect("p"); err != nil {
		t.Fatal(err)
	}
	e.waitHistory(t, "Connected,Reconnecting")
	if calls.Load() != 6 {
		t.Fatalf("drop after %d probes", calls.Load())
	}
	e.waitHistory(t, "Reconnecting,Connected")
	if e.m.Status().ProfileID != "spare" || len(e.failovers()) != 1 {
		t.Fatal("outage did not fail over")
	}
}
