package session

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"splitway/internal/engine"
	"splitway/internal/profile"
	"splitway/internal/rules"
)

type proxyExit struct{ engine.Adapter }

func (p proxyExit) Start(ctx context.Context) (engine.Exit, error) {
	_, err := p.Adapter.Start(ctx)
	return engine.Exit{Outbound: json.RawMessage(`{"type":"direct"}`)}, err
}

type proxyPlane struct {
	*dataPlane
	read func(context.Context) (uint64, uint64, error)
}

func (p *proxyPlane) ProxyTraffic(ctx context.Context, exited <-chan struct{}) (uint64, uint64, error) {
	p.mu.Lock()
	current := p.exited
	p.mu.Unlock()
	if exited != current {
		return 0, 0, errors.New("old process")
	}
	return p.read(ctx)
}

func proxyEnv(t *testing.T, read func(context.Context) (uint64, uint64, error)) *policyEnv {
	t.Helper()
	pe := newPolicyEnv(t)
	newEngine := pe.m.d.Engine
	pe.m.d.Engine = func(p profile.Profile) (Engine, error) {
		e, err := newEngine(p)
		e.Adapter = proxyExit{e.Adapter}
		return e, err
	}
	pe.m.d.DataPlane = &proxyPlane{pe.dp, read}
	return pe
}

func TestProxySessionTraffic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var up, down uint64
		var fail bool
		set := func(u, d uint64, failed bool) {
			mu.Lock()
			defer mu.Unlock()
			up, down, fail = u, d, failed
		}
		pe := proxyEnv(t, func(context.Context) (uint64, uint64, error) {
			mu.Lock()
			defer mu.Unlock()
			if fail {
				return 0, 0, errors.New("no statistics")
			}
			return up, down, nil
		})
		m := pe.m
		var last TrafficEvent
		var connected StateEvent
		publish := m.d.Publish
		m.d.Publish = func(name string, v any) {
			mu.Lock()
			defer mu.Unlock()
			switch e := v.(type) {
			case TrafficEvent:
				last = e
			case StateEvent:
				if e.State == Connected {
					connected = e
				}
			}
			publish(name, v)
		}
		if err := m.Connect("p1"); err != nil {
			t.Fatal(err)
		}
		check := func(state string, wantUp, wantDown uint64) Status {
			t.Helper()
			synctest.Wait()
			s := m.Status()
			mu.Lock()
			defer mu.Unlock()
			if s.State != Connected || s.TrafficEpoch == "" || s.TrafficEpoch != connected.TrafficEpoch || s.TrafficState != state || s.BytesUp != wantUp || s.BytesDown != wantDown || s.SampledAt.IsZero() != (state != "available") {
				t.Fatalf("status %+v, event %+v", s, connected)
			}
			if last.TrafficEpoch != s.TrafficEpoch || last.TrafficState != state || last.BytesUp != s.BytesUp || last.BytesDown != s.BytesDown || !last.SampledAt.Equal(s.SampledAt) {
				t.Fatalf("event %+v disagrees with status %+v", last, s)
			}
			return s
		}
		first := check("available", 0, 0)
		set(701, 907, false)
		time.Sleep(time.Second)
		check("available", 701, 907)
		set(0, 0, true)
		time.Sleep(3 * time.Second)
		check("unavailable", 0, 0)
		set(832, 1130, false)
		time.Sleep(time.Second)
		after := check("available", 832, 1130)
		if after.TrafficEpoch != first.TrafficEpoch {
			t.Fatal("temporary outage changed epoch")
		}
		m.NotifyNetwork(NetEvent{Kind: NetworkChanged})
		synctest.Wait()
		second := check("available", 0, 0)
		if second.TrafficEpoch == first.TrafficEpoch || pe.dp.startCount() != 1 {
			t.Fatal("reused process needs new session and baseline")
		}
		pe.mu.Lock()
		pe.list.Rules = append(pe.list.Rules, rules.Rule{Kind: rules.IP, Value: "198.51.100.1"})
		pe.mu.Unlock()
		m.PolicyChanged()
		synctest.Wait()
		set(900, 1300, false)
		time.Sleep(time.Second)
		if check("available", 68, 170).TrafficEpoch != second.TrafficEpoch {
			t.Fatal("live edit reset counters")
		}
		set(899, 1300, false)
		time.Sleep(time.Second)
		check("unavailable", 0, 0)
		set(1500, 1300, false)
		time.Sleep(2 * time.Second)
		check("unavailable", 0, 0)
		pe.dp.Stop()
		synctest.Wait()
		if check("available", 1500, 1300).TrafficEpoch == second.TrafficEpoch {
			t.Fatal("old epoch after process change")
		}
		if err := m.Disconnect(); err != nil {
			t.Fatal(err)
		}
		if s := m.Status(); s.TrafficEpoch != "" || s.TrafficState != "" || !s.SampledAt.IsZero() || s.BytesUp != 0 || s.BytesDown != 0 {
			t.Fatalf("stale disconnected status %+v", s)
		}
	})
}

func TestProxyLostBaseline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var fail atomic.Bool
		fail.Store(true)
		pe := proxyEnv(t, func(context.Context) (uint64, uint64, error) {
			if fail.Load() {
				return 0, 0, errors.New("no reading")
			}
			return 1000, 2000, nil
		})
		m := pe.m
		if err := m.Connect("p1"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if s := m.Status(); s.TrafficState != "waiting" || s.BytesUp != 0 {
			t.Fatalf("waiting: %+v", s)
		}
		fail.Store(false)
		time.Sleep(time.Second)
		synctest.Wait()
		if s := m.Status(); s.BytesUp != 1000 {
			t.Fatalf("new process did not recover: %+v", s)
		}
		fail.Store(true)
		m.NotifyNetwork(NetEvent{Kind: Resume})
		synctest.Wait()
		fail.Store(false)
		time.Sleep(4 * time.Second)
		synctest.Wait()
		if s := m.Status(); s.State != Connected || s.TrafficState != "unavailable" || s.BytesUp != 0 {
			t.Fatalf("invented baseline: %+v", s)
		}
	})
}

func TestProxyPendingReadCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cancelled := false
		pe := proxyEnv(t, func(ctx context.Context) (uint64, uint64, error) {
			<-ctx.Done()
			cancelled = true
			return 9, 9, nil
		})
		if err := pe.m.Connect("p1"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if err := pe.m.Disconnect(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if !cancelled || pe.m.Status().BytesUp != 0 {
			t.Fatal("late sample or reader still active")
		}
	})
}
