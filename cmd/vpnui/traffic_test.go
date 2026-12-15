package main

import (
	"encoding/json"
	"testing"

	"splitway/internal/ipc"
	"splitway/internal/session"
)

func TestProxySnapshotEventOrdering(t *testing.T) {
	c := &ipc.Client{}
	v := &VPN{c: c}
	v.setLink(Link{Up: true})
	v.event("session.state", json.RawMessage(`{"state":"Connected","profileId":"p","trafficEpoch":"one","trafficState":"waiting"}`))
	old := v.Snapshot()
	version := v.stateVersion
	v.event("session.traffic", json.RawMessage(`{"trafficEpoch":"one","trafficState":"available","sampledAt":"2026-01-01T00:00:02Z","bytesUp":17,"bytesDown":23}`))
	v.applyRefresh(c, version, old.Settings, old)
	v.event("session.traffic", json.RawMessage(`{"trafficEpoch":"one","trafficState":"available","sampledAt":"2026-01-01T00:00:01Z","bytesUp":1,"bytesDown":2}`))
	if s := v.Snapshot().Status; s.BytesUp != 17 || s.BytesDown != 23 || s.TrafficState != "available" || s.SampledAt.IsZero() {
		t.Fatalf("new sample lost: %+v", s)
	}
	v.event("session.state", json.RawMessage(`{"state":"Connected","profileId":"p","trafficEpoch":"two","trafficState":"waiting"}`))
	v.event("session.traffic", json.RawMessage(`{"trafficEpoch":"one","trafficState":"available","sampledAt":"2026-01-01T00:00:03Z","bytesDown":99}`))
	v.event("session.traffic", json.RawMessage(`{"bytesDown":77}`))
	if s := v.Snapshot().Status; s.TrafficEpoch != "two" || s.BytesDown != 0 || s.TrafficState != "waiting" || !s.SampledAt.IsZero() {
		t.Fatalf("previous session leaked: %+v", s)
	}
	v.event("session.traffic", json.RawMessage(`{"trafficEpoch":"two","trafficState":"available","sampledAt":"2026-01-01T00:00:04Z","bytesUp":33}`))
	v.setLink(Link{})
	if s := v.Snapshot().Status; s.TrafficEpoch != "" || s.BytesUp != 0 || !s.SampledAt.IsZero() {
		t.Fatalf("link lost: %+v", s)
	}
}

func TestProxyTrafficDuringFirstRefresh(t *testing.T) {
	c := &ipc.Client{}
	v := &VPN{c: c}
	v.setLink(Link{Up: true})
	fresh := Snapshot{Status: session.Status{State: session.Connected, ProfileID: "p", TrafficMeta: session.TrafficMeta{TrafficEpoch: "one", TrafficState: "waiting"}}}
	v.event("session.traffic", json.RawMessage(`{"trafficEpoch":"one","trafficState":"available","sampledAt":"2026-01-01T00:00:02Z","bytesDown":23}`))
	v.applyRefresh(c, 0, fresh.Settings, fresh)
	if s := v.Snapshot().Status; s.TrafficEpoch != "one" || s.BytesDown != 23 {
		t.Fatalf("lost initial update: %+v", s)
	}
}
