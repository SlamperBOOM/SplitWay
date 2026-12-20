package main

import (
	"encoding/json"
	"reflect"
	"slices"

	"splitway/internal/ipc"
	"splitway/internal/session"
	"splitway/internal/store"
)

// Operation tracks GUI commands independently of confirmed service state.
type Operation struct {
	Kind     string `json:"kind"`
	Revision uint64 `json:"revision"`
}

func (v *VPN) Operation() Operation { return v.Snapshot().Operation }

// Snapshot is the GUI's latest view of the service (T009), kept from the service's events and
// from the results of the GUI's own calls. The tray and the notifications are drawn from it, so
// neither has to call the service while the pipe is busy delivering events.
type Snapshot struct {
	Operation Operation
	Link      Link
	Status    session.Status
	Profiles  []ipc.ProfileInfo
	Settings  store.Settings
	synced    bool // status and settings loaded together for this pipe
}

// OnChange registers f; it is called with the snapshots before and after every change except
// traffic counters, on the goroutine that made the change.
func (v *VPN) OnChange(f func(prev, next Snapshot)) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.listeners = append(v.listeners, f)
}

// Snapshot returns the current view.
func (v *VPN) Snapshot() Snapshot {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.snap
}

// change applies f to the snapshot and tells the listeners if anything changed. f must replace
// Profiles, not edit it in place, so prev keeps the old list.
func (v *VPN) change(f func(*Snapshot)) {
	v.mu.Lock()
	prev := v.snap
	f(&v.snap)
	next := v.snap
	ls := slices.Clone(v.listeners)
	v.mu.Unlock()
	if reflect.DeepEqual(prev, next) {
		return
	}
	if prev.Operation != next.Operation {
		v.notices.operationChanged(next.Operation)
	}
	for _, l := range ls {
		l(prev, next)
	}
}

// event keeps the snapshot in step with a service event.
func (v *VPN) event(name string, data json.RawMessage) {
	v.notices.serviceEvent(name, data)
	switch name {
	case "session.state":
		var ev session.StateEvent
		if json.Unmarshal(data, &ev) != nil {
			return
		}
		v.change(func(s *Snapshot) {
			v.stateVersion++
			if s.Operation.Kind == "connect" && ev.State != session.Disconnected {
				s.Operation.clear()
			}
			v.pendingTraffic = nil
			if ev.State != s.Status.State || ev.ProfileID != s.Status.ProfileID || ev.TrafficEpoch != s.Status.TrafficEpoch {
				s.Status.BytesUp, s.Status.BytesDown = 0, 0
				s.Status.TrafficMeta = ev.TrafficMeta
			}
			s.Status.State, s.Status.ProfileID, s.Status.Attempt, s.Status.LastError = ev.State, ev.ProfileID, ev.Attempt, ev.Error
		})
	case "subscription.updated": // its profiles may have changed: the tray lists them
		go v.refresh()
	case "session.traffic": // every second while connected: no listener cares, so none is called
		var ev session.TrafficEvent
		if json.Unmarshal(data, &ev) == nil {
			v.mu.Lock()
			st := &v.snap.Status
			switch {
			case ev.TrafficEpoch == "" && st.TrafficEpoch == "":
				st.BytesUp, st.BytesDown = ev.BytesUp, ev.BytesDown
			case ev.TrafficEpoch != "" && st.TrafficEpoch == ev.TrafficEpoch && st.State == session.Connected:
				if mergeTraffic(st, ev) {
					v.stateVersion++
				}
			case ev.TrafficEpoch != "" && !v.snap.synced && st.TrafficEpoch == "" && v.snap.Link.Up:
				// On a fresh pipe the first event can overtake session.status.
				v.pendingTraffic = &ev
			}
			v.mu.Unlock()
		}
	}
}

// The epoch is checked by the caller before merging any counters.
func mergeTraffic(st *session.Status, ev session.TrafficEvent) bool {
	if ev.TrafficState == "available" {
		if ev.SampledAt.IsZero() || !ev.SampledAt.After(st.SampledAt) {
			return false
		}
	} else if ev.TrafficState == "waiting" && st.TrafficState != "waiting" {
		return false
	}
	st.TrafficMeta = ev.TrafficMeta
	st.BytesUp, st.BytesDown = ev.BytesUp, ev.BytesDown
	return true
}

// refresh reads the session, profiles and settings from the service. It must not run on the
// goroutine that drains the pipe's events (loop): the answers arrive behind them.
func (v *VPN) refresh() {
	v.mu.Lock()
	c, version := v.c, v.stateVersion
	v.mu.Unlock()
	st, err := v.Status()
	if err != nil {
		return
	}
	ps, err := v.ListProfiles()
	if err != nil {
		return
	}
	before := v.Snapshot().Settings
	set, err := v.GetSettings()
	if err != nil {
		return
	}
	v.applyRefresh(c, version, before, Snapshot{Status: st, Profiles: ps, Settings: set})
}

func (v *VPN) applyRefresh(c *ipc.Client, version uint64, before store.Settings, fresh Snapshot) {
	v.change(func(s *Snapshot) {
		if c == nil || c != v.c || !s.Link.Up {
			return
		}
		// A session event may have arrived while we fetched profiles and settings.
		if version == v.stateVersion {
			s.Status = fresh.Status
			if pending := v.pendingTraffic; pending != nil && pending.TrafficEpoch == s.Status.TrafficEpoch && s.Status.State == session.Connected {
				mergeTraffic(&s.Status, *pending)
			}
			v.stateVersion++
		}
		// Keep a newer language or mute choice made during settings.get.
		if s.Settings == before {
			s.Settings = fresh.Settings
		}
		s.Profiles = fresh.Profiles
		v.pendingTraffic = nil
		s.synced = true
	})
}

// refreshProfiles follows a profile change made from the GUI.
func (v *VPN) refreshProfiles() {
	if ps, err := v.ListProfiles(); err == nil {
		v.change(func(s *Snapshot) { s.Profiles = ps })
	}
}
