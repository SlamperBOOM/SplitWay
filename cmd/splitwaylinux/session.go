//go:build (linux && !android) || darwin

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"strings"
	"time"

	"splitway/internal/platform/linux"
	"splitway/internal/profile"
	"splitway/internal/store"
)

func (v *VPN) StartService() error {
	link := v.Link()
	if link.Up {
		return nil
	}
	if link.Reason == "access" {
		return errors.New("INSUFFICIENT_RIGHTS: Permission denied")
	}
	if v.desktop.activate != nil && v.desktop.activate() == nil {
		if current := v.Link(); current.Up {
			v.notify("service.link", current)
			return nil
		}
	}
	return errors.New("SERVICE_NOT_RUNNING: Cannot activate SplitWay socket")
}

func (v *VPN) inUse(id string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.stop != nil && (id == v.status.ProfileID || id == v.nextID)
}
func (v *VPN) signalApply() {
	if v.edits != nil {
		select {
		case v.edits <- struct{}{}:
		default:
		}
	}
}
func (v *VPN) requestApply() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.signalApply()
}
func (v *VPN) Connect(id string) error {
	if !profileIDPattern.MatchString(id) {
		return profile.ErrNotFound
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.installing {
		return errBusy
	}
	if v.stop != nil {
		if v.op.Kind != "" || v.status.State != "Connected" || v.status.ProfileID == id {
			return errBusy
		}
		v.nextID = id
		v.publish("connect")
		v.signalApply()
		return nil
	}
	ctx, cancel := context.WithCancel(v.context())
	v.stop = cancel
	v.edits = make(chan struct{}, 1)
	v.finished = make(chan struct{})
	v.status = idle()
	v.status.State = "Connecting"
	v.status.ProfileID = id
	v.publish("connect")
	go func() {
		code := v.runSession(ctx, id, v.edits)
		v.mu.Lock()
		cancel()
		v.stop = nil
		v.nextID = ""
		v.edits = nil
		v.delayMS = 0
		v.status = idle()
		if code != "" {
			v.status.State = "Failed"
			v.status.LastError = &ErrorInfo{Code: code}
		}
		v.publish("")
		close(v.finished)
		v.mu.Unlock()
		v.dataMu.Lock()
		if v.lib.subscriptions.Connected != nil && v.lib.subscriptions.Reap() == nil {
			v.notify("subscription.updated", map[string]string{})
		}
		v.dataMu.Unlock()
	}()
	return nil
}
func (v *VPN) Disconnect() error      { return v.stopSession("disconnect") }
func (v *VPN) CancelReconnect() error { return v.stopSession("cancel") }
func (v *VPN) stopSession(kind string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.stop != nil && v.op.Kind != "disconnect" && v.op.Kind != "cancel" {
		v.stop()
		v.publish(kind)
	}
	return nil
}

// Keep the timeout outside the stream decoder: a timed out Decode cannot
// resume a partial reply. A missed scheduler interval across the deadline
// allows at most one more heartbeat and its write timeout on the same socket.
// Neither traffic samples nor a second pause renew this window.
type serviceDeadline struct {
	at       time.Time
	extended bool
}

func (d *serviceDeadline) expired(last, now time.Time) bool {
	if d.at.IsZero() || now.Before(d.at) {
		return false
	}
	if !d.extended && last.Before(d.at) && now.Sub(last) >= linux.Handshake {
		d.at = now.Add(linux.Heartbeat + linux.Handshake)
		d.extended = true
		return false
	}
	return true
}

func (v *VPN) disconnectAndWait() error {
	v.mu.Lock()
	done := v.finished
	active := v.stop != nil
	v.mu.Unlock()
	if !active {
		return nil
	}
	if err := v.Disconnect(); err != nil {
		return err
	}
	last := time.Now()
	limit := serviceDeadline{at: last.Add(22 * time.Second)}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			if v.Status().State == "Failed" {
				return linux.ErrFirewall
			}
			return nil
		case <-ticker.C:
			now := time.Now()
			if limit.expired(last, now) {
				return errBusy
			}
			last = now
		}
	}
}

func (v *VPN) requestFor(id string) (linux.Request, string) {
	v.dataMu.Lock()
	req, err := v.lib.connectRequest(id)
	v.dataMu.Unlock()
	if err == nil {
		return req, ""
	}
	code, _, _ := strings.Cut(err.Error(), ":")
	switch code {
	case "RULE_INVALID", "LINUX_SECRET", "LINUX_APP":
		return req, code
	}
	return req, "PROFILE_INVALID"
}
func (v *VPN) fallback(id string, tried map[string]bool) string {
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	ps, i, err := v.lib.lookup(id)
	if err != nil {
		return ""
	}
	next := ps[i].FailoverProfileID
	if next != "" && next != id && !tried[next] && slices.ContainsFunc(ps, func(p Profile) bool { return p.ID == next }) {
		return next
	}
	return ""
}

type attemptResult struct {
	relays    linux.RelayAddresses
	code      string
	next      string
	ready     bool
	keep      bool
	requested bool
}

func (v *VPN) runSession(ctx context.Context, id string, edits <-chan struct{}) string {
	retry, keep := false, false
	var addresses linux.RelayAddresses
	tried := make(map[string]bool)
	failures, attempt := 0, 0
	for {
		if ctx.Err() != nil {
			if keep && v.context().Err() == nil && v.releaseLock() != nil {
				return "LINUX_FIREWALL"
			}
			return ""
		}
		req, errCode := v.requestFor(id)
		if errCode != "" {
			return errCode
		}
		req.Resume = retry && keep
		if !retry && req.KillSwitch {
			addresses, _ = v.bootstrap(ctx, id, false)
		}
		if req.Resume {
			req.Relays = addresses
		}
		// A protected outage may never downgrade to an unprotected backup.
		if keep {
			req.KillSwitch = true
		}
		result := v.attempt(ctx, id, req, edits)
		if result.code == "" && result.next == "" {
			return ""
		}
		// A hold is acknowledged by POLICY_RELOAD. A failed or lost reply
		// must not start another profile while cleanup is unconfirmed.
		if result.next != "" && result.code != "" && result.code != "POLICY_RELOAD" {
			return result.code
		}
		keep = result.keep
		if result.relays != nil {
			addresses = result.relays
		}
		if ctx.Err() != nil {
			if v.context().Err() != nil {
				return ""
			}
			// Once the service has the request, it owns cleanup and release.
			// A second connection must not unlock after a failed stop or EOF.
			// Cancellation between attempts can still release a confirmed hold.
			if result.requested && !(result.next != "" && result.code == "POLICY_RELOAD") {
				return result.code
			}
			if keep && v.releaseLock() != nil {
				return "LINUX_FIREWALL"
			}
			return ""
		}
		if result.ready {
			failures, attempt = 0, 0
			clear(tried)
		}
		if !retry && !result.ready && result.next == "" {
			return result.code
		}
		switch result.code {
		case "PROFILE_INVALID", "RULE_INVALID", "LINUX_APP", "LINUX_SECRET", "LINUX_FIREWALL", "LINUX_LOCKED", "BAD_REQUEST", "AUTH_FAILED":
			return result.code
		}
		immediate := result.next != "" || result.code == "POLICY_RELOAD"
		if result.next != "" {
			id = result.next
		}
		if !immediate && !result.ready {
			failures++
			if failures >= 3 {
				if next := v.fallback(id, tried); next != "" {
					tried[id] = true
					v.notify("session.failover", map[string]string{"from": id, "to": next})
					id = next
					failures = 0
					immediate = true
				}
			}
		}
		retry = true
		attempt++
		v.mu.Lock()
		if ctx.Err() == nil {
			v.status = idle()
			v.status.State = "Reconnecting"
			v.status.Attempt = attempt
			v.status.ProfileID = id
			v.delayMS = 0
			if result.code != "" && result.code != "POLICY_RELOAD" {
				v.status.LastError = &ErrorInfo{Code: result.code}
			}
			v.publish("")
		}
		v.mu.Unlock()
		if !immediate && failures > 0 {
			d := min(30*time.Second, time.Second<<min(5, failures-1))
			if v.pause != nil {
				d = v.pause(failures)
			}
			select {
			case <-ctx.Done():
			case <-edits:
			case <-time.After(d):
			}
		}
	}
}

func (v *VPN) online(id string, proxy bool) {
	v.status = idle()
	v.status.State = "Connected"
	v.status.ProfileID = id
	v.status.StartedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if proxy {
		v.status.TrafficEpoch = store.NewID()
		v.status.TrafficState = "waiting"
	}
	v.publish("")
}
func (v *VPN) onTraffic(r linux.Reply) {
	if v.status.State != "Connected" || v.status.TrafficEpoch == "" {
		return
	}
	v.status.BytesUp, v.status.BytesDown = r.BytesUp, r.BytesDown
	v.status.TrafficState = "available"
	v.status.SampledAt = time.Now().UTC().Format(time.RFC3339Nano)
	v.notify("session.traffic", v.status)
}
func (v *VPN) remember(id string) {
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	state := v.Status()
	if state.ProfileID == id && state.State == "Connected" {
		_, _ = v.lib.settings.Update(func(s *store.Settings) error { s.LastProfileID = id; return nil })
	}
}
func (v *VPN) applied(id string, n int, start time.Time) {
	v.notify("policy.applied", map[string]any{"profileId": id, "ruleCount": n, "durationMs": time.Since(start).Milliseconds()})
}

// One goroutine owns all writes to the authenticated session socket.
// EOF, service loss and an explicit manual stop have different lock behavior.
func (v *VPN) attempt(ctx context.Context, id string, req linux.Request, edits <-chan struct{}) (out attemptResult) {
	out = attemptResult{code: "SERVICE_NOT_RUNNING", keep: req.Resume}
	c, err := v.dial(ctx)
	if err != nil {
		return
	}
	done := make(chan struct{})
	defer close(done)
	defer c.Close()
	if ctx.Err() != nil {
		return
	}
	write := func(value any) error {
		_ = c.SetWriteDeadline(time.Now().Add(linux.Handshake))
		if s, ok := value.(string); ok {
			_, e := c.Write([]byte(s))
			return e
		}
		return json.NewEncoder(c).Encode(value)
	}
	out.requested = true
	if write(req) != nil {
		return
	}
	out.keep = req.KillSwitch
	replies := make(chan linux.Reply)
	last := time.Now()
	heartbeat := serviceDeadline{at: last.Add(time.Minute)}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	go readReplies(c, done, replies)
	ending := ctx.Done()
	var applyAt time.Time
	var change <-chan struct{}
	var command serviceDeadline
	var pendingCode string
	for {
		select {
		case <-ending:
			ending = nil
			change = nil
			if v.context().Err() != nil {
				return
			}
			if write("X") != nil {
				return
			}
			command = serviceDeadline{at: time.Now().Add(16 * time.Second)}
		case <-ticker.C:
			now := time.Now()
			if command.expired(last, now) || heartbeat.expired(last, now) {
				return
			}
			last = now
		case <-change:
			change = nil
			v.mu.Lock()
			next := v.nextID
			v.nextID = ""
			v.mu.Unlock()
			if next == "" {
				next = id
			}
			changed, code := v.requestFor(next)
			if ctx.Err() != nil {
				continue
			}
			if code != "" && next != id {
				v.mu.Lock()
				if ctx.Err() == nil {
					v.publish("")
				}
				v.mu.Unlock()
				v.notify("warning", ErrorInfo{Code: code})
				change = edits
				continue
			}
			if next != id || changed.KillSwitch != req.KillSwitch || changed.Link != req.Link || code != "" {
				// A manual switch can target a third server, outside the
				// original failover pair. Resolve it while this tunnel still
				// carries DNS. A hold deliberately blocks the system resolver.
				if code == "" && changed.KillSwitch && (next != id || changed.Link != req.Link || !req.KillSwitch) {
					addresses, resolved := v.bootstrap(ctx, next, true)
					if ctx.Err() != nil {
						continue
					}
					if !resolved {
						v.mu.Lock()
						if ctx.Err() == nil {
							v.publish("")
						}
						v.mu.Unlock()
						v.notify("warning", ErrorInfo{Code: "VERIFY_FAILED"})
						change = edits
						continue
					}
					out.relays = addresses
				}
				pendingCode = code
				out.next = next
				if code == "" && req.KillSwitch && !changed.KillSwitch {
					if write("X") != nil {
						return
					}
				} else if write(linux.Request{Action: "hold"}) != nil {
					return
				}
				command = serviceDeadline{at: time.Now().Add(16 * time.Second)}
				continue
			}
			if req.Mode == changed.Mode && slices.Equal(req.Rules, changed.Rules) {
				change = edits
				continue
			}
			applyAt = time.Now()
			req = changed
			if write(linux.Request{Action: "apply", Mode: req.Mode, Rules: req.Rules}) != nil {
				return
			}
			command = serviceDeadline{at: time.Now().Add(15 * time.Second)}
		case r, ok := <-replies:
			if !ok {
				return
			}
			switch r.State {
			case "Connected":
				v.mu.Lock()
				if ctx.Err() == nil {
					heartbeat = serviceDeadline{at: time.Now().Add(4 * linux.Heartbeat)}
					if !out.ready {
						p, _, e := linux.ParseProfile(req.Link, "")
						out.ready = true
						v.online(id, e == nil && p.Protocol.IsProxy())
						change = edits
						go v.remember(id)
					}
				}
				v.mu.Unlock()
			case "Traffic":
				v.mu.Lock()
				v.onTraffic(r)
				v.mu.Unlock()
			case "Delay":
				v.mu.Lock()
				v.delayMS = r.DelayMS
				v.mu.Unlock()
			case "Applied":
				if !applyAt.IsZero() && ctx.Err() == nil {
					v.applied(id, len(req.Rules), applyAt)
					applyAt = time.Time{}
					change = edits
					command = serviceDeadline{}
				}
			case "Disconnected":
				out.code = ""
				out.keep = false
				return
			case "Failed":
				out.code = r.Code
				if out.code == "" {
					out.code = "BAD_REQUEST"
				}
				if pendingCode != "" && r.Code == "POLICY_RELOAD" {
					out.code = pendingCode
					out.next = ""
				}
				return
			default:
				out.code = "BAD_REQUEST"
				return
			}
		}
	}
}

func readReplies(c net.Conn, done <-chan struct{}, replies chan<- linux.Reply) {
	defer close(replies)
	dec := json.NewDecoder(c)
	for {
		var r linux.Reply
		if dec.Decode(&r) != nil {
			return
		}
		select {
		case <-done:
			return
		case replies <- r:
		}
	}
}
