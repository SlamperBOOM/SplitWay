package session

import (
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"customvpnclient/internal/platform/windows"
)

func TestReconnectPause(t *testing.T) {
	if got := reconnectPause(1); got != time.Second {
		t.Fatalf("first pause %v, want 1s", got)
	}
	prev := time.Duration(0)
	for n := 1; n <= 100; n++ {
		p := reconnectPause(n)
		if p < prev || p > time.Minute {
			t.Fatalf("pause(%d) = %v after %v: must grow and stay within 60s", n, p, prev)
		}
		prev = p
	}
	if prev != time.Minute {
		t.Fatalf("pause never reaches the 60s cap: %v", prev)
	}
}

// A sing-box crash reconnects without user action and ends Connected again.
func TestReconnectAfterDrop(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok"}, true)
	_ = e.m.Connect("p")
	e.waitState(t, Connected)
	e.dp.Stop()
	e.waitHistory(t, "Connected,Reconnecting,Connected")
	if e.dp.startCount() != 2 {
		t.Fatalf("data plane starts %d, want 2", e.dp.startCount())
	}
	if s := e.m.Status(); s.Attempt != 0 || s.ProfileID != "p" {
		t.Fatalf("status after reconnect %+v", s)
	}
}

// Kill switch on, engine dropped: while attempts fail, the filters stay (FR-023) and sing-box
// keeps running so bypassed traffic works (User Story 5, scenario 1), but the exit route is gone;
// pauses grow; session.cancelReconnect ends in Disconnected with nothing left.
func TestReconnectKillSwitchOnKeepsFilters(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "exit-unexpectedly"}, true)
	_ = e.m.Connect("p")
	e.waitState(t, Connected)
	e.setMode("p", "down") // unknown mode: every later attempt fails at engine start
	for deadline := time.Now().Add(5 * time.Second); e.m.Status().Attempt < 3; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("attempts do not advance: %+v history %s", e.m.Status(), e.history())
		}
	}
	if s := e.m.Status(); s.State != Reconnecting || s.LastError == nil {
		t.Fatalf("status %+v", s)
	}
	if ok, _ := e.filters.Installed(); !ok {
		t.Fatal("kill switch on but filters removed during reconnect")
	}
	if !e.dp.isRunning() || e.dp.startCount() != 1 {
		t.Fatalf("data plane not kept while reconnecting: running %v, starts %d", e.dp.isRunning(), e.dp.startCount())
	}
	if e.routes.Count() != 0 {
		t.Fatal("exit route left up between attempts")
	}
	e.mu.Lock()
	pauses := slices.Clone(e.pauses)
	e.mu.Unlock()
	if len(pauses) < 2 || pauses[0] != 1 || pauses[1] != 2 {
		t.Fatalf("pause attempts %v, want 1, 2, ...", pauses)
	}

	if err := e.m.CancelReconnect(); err != nil {
		t.Fatal(err)
	}
	e.waitState(t, Disconnected)
	e.clean(t)
}

// Kill switch off: no filters and no data plane while reconnecting, so direct routing is back.
func TestReconnectKillSwitchOff(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "exit-unexpectedly"}, false)
	_ = e.m.Connect("p")
	e.waitState(t, Connected)
	e.setMode("p", "down")
	for deadline := time.Now().Add(5 * time.Second); e.m.Status().Attempt < 3; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("attempts do not advance: %+v", e.m.Status())
		}
	}
	if ok, _ := e.filters.Installed(); ok || e.filters.Applies != 0 {
		t.Fatal("filters installed with kill switch off")
	}
	if e.dp.isRunning() {
		t.Fatal("data plane kept with kill switch off")
	}
	_ = e.m.Disconnect()
	e.waitState(t, Disconnected)
	e.clean(t)
}

// An engine that drops by itself is reconnected too.
func TestReconnectAfterEngineExit(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "exit-unexpectedly"}, true)
	_ = e.m.Connect("p")
	e.waitHistory(t, "Connected,Reconnecting,Connected")
	if s := e.m.Status(); s.LastError == nil || !strings.Contains(s.LastError.Message, "connection lost") {
		t.Fatalf("lastError %+v", s.LastError)
	}
}

// Rejected credentials during reconnect end in Failed without further attempts (FR-023).
func TestReconnectAuthRejectedStops(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok"}, true)
	_ = e.m.Connect("p")
	e.waitState(t, Connected)
	e.setMode("p", "fail-auth")
	e.dp.Stop()
	e.waitHistory(t, "Reconnecting,Failed,Disconnected")
	if s := e.m.Status(); s.LastError == nil || s.LastError.Code != "AUTH_FAILED" {
		t.Fatalf("lastError %+v", s.LastError)
	}
	e.mu.Lock()
	n := len(e.adapters)
	e.mu.Unlock()
	time.Sleep(300 * time.Millisecond)
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.adapters) != n {
		t.Fatal("engine started again after AUTH_FAILED")
	}
	if ok, _ := e.filters.Installed(); ok {
		t.Fatal("filters left after Failed")
	}
}

// A network change or wake while connected reconnects (FR-023); events while idle are ignored.
func TestNetworkChangeReconnects(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok"}, true)
	e.net.Send(windows.NetEvent{Kind: windows.NetworkChanged}) // idle: must not matter
	time.Sleep(50 * time.Millisecond)
	_ = e.m.Connect("p")
	e.waitState(t, Connected)
	time.Sleep(100 * time.Millisecond)
	if e.dp.startCount() != 1 {
		t.Fatalf("an event from before the connect reconnected: starts %d", e.dp.startCount())
	}
	e.net.Send(windows.NetEvent{Kind: windows.NetworkChanged, Interface: "Wi-Fi"})
	e.waitHistory(t, "Connected,Reconnecting,Connected")
	e.net.Send(windows.NetEvent{Kind: windows.Resume})
	e.waitHistory(t, "Connected,Reconnecting,Connected,Reconnecting,Connected")
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.dp.startCount() != 1 || len(e.adapters) != 3 {
		t.Fatalf("data plane starts %d (want 1, kept), engines %d (want 3)", e.dp.startCount(), len(e.adapters))
	}
}

func TestCancelReconnectWhenNotReconnecting(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok"}, true)
	_ = e.m.Connect("p")
	e.waitState(t, Connected)
	if err := e.m.CancelReconnect(); err != nil {
		t.Fatal(err)
	}
	if e.m.Status().State != Connected {
		t.Fatal("cancelReconnect ended a connected session")
	}
}

// A failed probe after reconnect restarts the kept data plane on the next attempt.
func TestReconnectVerifyFailureRestartsDataPlane(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok"}, true)
	_ = e.m.Connect("p")
	e.waitState(t, Connected)
	e.mu.Lock()
	e.verify = errors.New("probe: no answer")
	e.mu.Unlock()
	e.net.Send(windows.NetEvent{Kind: windows.NetworkChanged})
	for deadline := time.Now().Add(5 * time.Second); e.m.Status().Attempt < 3; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("attempts do not advance: %+v", e.m.Status())
		}
	}
	e.mu.Lock()
	e.verify = nil
	e.mu.Unlock()
	e.waitState(t, Connected)
	if e.dp.startCount() < 2 {
		t.Fatalf("data plane never restarted after a failed probe: starts %d", e.dp.startCount())
	}
}

// While sing-box's TUN is up the system reports no physical resolver; a reconnect must not read
// that as a config change and restart the data plane (002 lab run 4: bypass broke on AWG).
func TestReconnectKeepsDataPlaneWhenLocalDNSHidden(t *testing.T) {
	pe := newPolicyEnv(t)
	var calls int
	pe.m.d.LocalDNS = func() []netip.Addr {
		pe.mu.Lock()
		defer pe.mu.Unlock()
		calls++
		if calls == 1 {
			return []netip.Addr{netip.MustParseAddr("192.168.1.1")}
		}
		return nil
	}
	_ = pe.m.Connect("p1")
	pe.waitState(t, Connected)
	pe.net.Send(windows.NetEvent{Kind: windows.NetworkChanged})
	pe.waitHistory(t, "Connected,Reconnecting,Connected")
	if pe.dp.startCount() != 1 || !strings.Contains(pe.dp.cfg(), "192.168.1.1") {
		t.Fatalf("data plane restarted or lost the local resolver: starts %d", pe.dp.startCount())
	}
}

// One failed probe while the server is away must not restart the data plane: bypassed traffic
// depends on it (User Story 5, scenario 1).
func TestReconnectSingleVerifyFailureKeepsDataPlane(t *testing.T) {
	e := newEnv(t, map[string]string{"p": "start-ok"}, true)
	_ = e.m.Connect("p")
	e.waitState(t, Connected)
	e.mu.Lock()
	e.verify = errors.New("probe: no answer")
	e.mu.Unlock()
	e.net.Send(windows.NetEvent{Kind: windows.NetworkChanged})
	for deadline := time.Now().Add(5 * time.Second); e.m.Status().Attempt < 2; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no attempt: %+v", e.m.Status())
		}
	}
	e.mu.Lock()
	e.verify = nil
	e.mu.Unlock()
	e.waitState(t, Connected)
	if e.dp.startCount() != 1 {
		t.Fatalf("data plane restarted after one failed probe: starts %d", e.dp.startCount())
	}
}
