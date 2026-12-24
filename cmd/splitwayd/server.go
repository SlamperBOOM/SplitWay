//go:build !windows && !android

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"splitway/internal/engine"
	"splitway/internal/platform/linux"
	"splitway/internal/policy"
	"splitway/internal/profile"
)

type firewall interface {
	Active(context.Context) (bool, error)
	Replace(context.Context, uint32, []netip.Prefix, bool) (func(context.Context) bool, error)
	Lock(context.Context, uint32) (func(context.Context) bool, error)
	Unlock(context.Context, uint32) error
}

var errManualStop = errors.New("manual disconnect")

type server struct {
	measure   func(context.Context, linux.ProbeLinks) []int64
	measuring atomic.Bool
	owner     atomic.Uint32
	guard     firewall
	busy      atomic.Bool
	run       func(context.Context, profile.Profile, engine.Secrets, policy.Plan, linux.Arm, linux.Control) error
}

func (s *server) serve(parent context.Context, c net.Conn, uid uint32) {
	defer c.Close()
	var writeMu sync.Mutex
	reply := func(r linux.Reply) bool {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = c.SetWriteDeadline(time.Now().Add(linux.Handshake))
		return json.NewEncoder(c).Encode(r) == nil
	}
	send := func(state, code string) bool { return reply(linux.Reply{State: state, Code: code}) }
	_ = c.SetReadDeadline(time.Now().Add(linux.Handshake))
	reader := bufio.NewReader(c)
	request, err := linux.ReadRequest(reader)
	if err != nil {
		send("Failed", "BAD_REQUEST")
		return
	}
	control := request.Action == "ping" || request.Action == "unlock" || request.Action == "latency"
	if (request.Action == "latency") != (len(request.Probes) > 0) {
		send("Failed", "BAD_REQUEST")
		return
	}
	if control && (request.Link != "" || request.Mode != "" || len(request.Rules) != 0 || request.KillSwitch || request.LAN || request.Resume || request.Stats) {
		send("Failed", "BAD_REQUEST")
		return
	}
	if request.Action == "latency" {
		if s.measure == nil || !s.measuring.CompareAndSwap(false, true) {
			send("Failed", "LINUX_IN_USE")
			return
		}
		defer s.measuring.Store(false)
		ctx, cancel := context.WithTimeout(parent, 7*time.Second)
		defer cancel()
		active, e := s.guard.Active(ctx)
		if e != nil || (active || s.busy.Load()) && s.owner.Load() != uid {
			send("Failed", "LINUX_LOCKED")
			return
		}
		reply(linux.Reply{State: "Measured", Measurements: s.measure(ctx, request.Probes)})
		return
	}
	if request.Action == "ping" {
		var blocked bool
		if !s.busy.Load() {
			blocked, err = s.guard.Active(parent)
			if err != nil {
				send("Failed", "LINUX_FIREWALL")
				return
			}
		}
		_ = c.SetWriteDeadline(time.Now().Add(linux.Handshake))
		_ = json.NewEncoder(c).Encode(linux.Reply{State: "Ready", Blocked: blocked})
		return
	}
	if request.Action != "connect" && request.Action != "unlock" {
		send("Failed", "BAD_REQUEST")
		return
	}
	if !s.busy.CompareAndSwap(false, true) {
		send("Failed", "LINUX_IN_USE")
		return
	}
	// Settle all cleanup before a terminal reply. A caller may immediately
	// open another session as soon as it receives that reply.
	finish := func(state, code string) {
		s.owner.Store(0)
		s.busy.Store(false)
		send(state, code)
	}
	if request.Action == "unlock" {
		if err := s.guard.Unlock(parent, uid); err != nil {
			if errors.Is(err, linux.ErrLocked) {
				finish("Failed", "LINUX_LOCKED")
			} else {
				finish("Failed", "LINUX_FIREWALL")
			}
		} else {
			finish("Ready", "")
		}
		return
	}
	p, secrets, err := linux.ParseProfile(request.Link, "")
	if err != nil {
		finish("Failed", "PROFILE_INVALID")
		return
	}
	plan, err := linux.Plan(request.Mode, request.Rules)
	if err != nil {
		if errors.Is(err, linux.ErrApp) {
			finish("Failed", "LINUX_APP")
		} else {
			finish("Failed", "RULE_INVALID")
		}
		return
	}
	active, err := s.guard.Active(parent)
	if err != nil {
		finish("Failed", "LINUX_FIREWALL")
		return
	}
	if active && (!request.Resume || !request.KillSwitch) {
		finish("Failed", "LINUX_LOCKED")
		return
	}
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	_ = c.SetReadDeadline(time.Time{})
	// EOF, service shutdown or malformed data must never release the firewall.
	changes := make(chan policy.Plan, 1)
	go func() {
		for {
			b, e := reader.ReadByte()
			if e != nil {
				cancel(nil)
				return
			}
			if b == 'X' {
				cancel(errManualStop)
				return
			}
			if b != '{' || reader.UnreadByte() != nil {
				cancel(nil)
				return
			}
			update, e := linux.ReadRequest(reader)
			if len(update.Probes) > 0 {
				cancel(nil)
				return
			}
			if e == nil && update.Action == "hold" && update.Mode == "" && len(update.Rules) == 0 && update.Link == "" && !update.KillSwitch && !update.Resume && !update.Stats && !update.LAN {
				cancel(linux.ErrReload)
				return
			}
			if e != nil || update.Action != "apply" || update.Link != "" || update.KillSwitch || update.Resume || update.Stats || update.LAN {
				cancel(nil)
				return
			}
			next, e := linux.Plan(update.Mode, update.Rules)
			if e != nil {
				cancel(e)
				return
			}
			select {
			case changes <- next:
			case <-ctx.Done():
				return
			}
		}
	}()
	var arm linux.Arm
	var armed bool
	if request.KillSwitch {
		arm = func(ctx context.Context) (func(context.Context) bool, error) {
			var check func(context.Context) bool
			var err error
			if active {
				check, err = s.guard.Replace(ctx, uid, nil, false)
			} else {
				check, err = s.guard.Lock(ctx, uid)
			}
			armed = err == nil
			return check, err
		}
	}
	ready := false
	var ticker *time.Ticker
	var heartbeatDone chan struct{}
	ctl := linux.Control{Owner: uid, Resolve: request.Relays.Resolve, Changes: changes, Updated: func() {
		if !send("Applied", "") {
			cancel(nil)
		}
	}}
	if request.Stats {
		ctl.Traffic = func(up, down uint64) {
			if !reply(linux.Reply{State: "Traffic", BytesUp: up, BytesDown: down}) {
				cancel(nil)
			}
		}
		ctl.Delay = func(ms int64) {
			if !reply(linux.Reply{State: "Delay", DelayMS: ms}) {
				cancel(nil)
			}
		}
	}
	if request.LAN && request.KillSwitch {
		ctl.Local = func(ctx context.Context, must []netip.Prefix) (func(context.Context) bool, error) {
			return s.guard.Replace(ctx, uid, must, true)
		}
	}
	ctl.Ready = func() {
		if ctx.Err() != nil || !send("Connected", "") {
			cancel(nil)
			return
		}
		s.owner.Store(uid)
		ready = true
		ticker = time.NewTicker(linux.Heartbeat)
		heartbeatDone = make(chan struct{})
		go func() {
			defer close(heartbeatDone)
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if !send("Connected", "") {
						cancel(nil)
						return
					}
				}
			}
		}()
	}
	err = s.run(ctx, p, secrets, plan, arm, ctl)
	s.owner.Store(0)
	cleanupFailed := errors.Is(err, linux.ErrRouteCleanup)
	stopped := !cleanupFailed && errors.Is(context.Cause(ctx), errManualStop)
	if !cleanupFailed && errors.Is(context.Cause(ctx), linux.ErrReload) {
		err = linux.ErrReload
	}
	cancel(nil)
	if ready {
		ticker.Stop()
		<-heartbeatDone
	}
	if armed && request.LAN && !stopped {
		recovery, finishLock := context.WithTimeout(context.Background(), 4*time.Second)
		if _, e := s.guard.Replace(recovery, uid, nil, false); e != nil {
			err = linux.ErrFirewall
		}
		finishLock()
	}
	if stopped && armed {
		if releaseErr := s.guard.Unlock(parent, uid); releaseErr != nil {
			finish("Failed", "LINUX_FIREWALL")
			return
		}
	}
	// Never return parser errors, process output, destinations or credentials over IPC.
	if stopped {
		finish("Disconnected", "")
		return
	}
	code := "ENGINE_START_FAILED"
	if errors.Is(err, linux.ErrLocked) {
		code = "LINUX_LOCKED"
	} else if errors.Is(err, linux.ErrAuth) {
		code = "AUTH_FAILED"
	} else if errors.Is(err, linux.ErrReload) {
		code = "POLICY_RELOAD"
	} else if errors.Is(err, linux.ErrFirewall) {
		code = "LINUX_FIREWALL"
	} else if errors.Is(err, linux.ErrApp) {
		code = "LINUX_APP"
	} else if ready || (err != nil && strings.HasPrefix(err.Error(), "VERIFY_FAILED")) {
		code = "VERIFY_FAILED"
	}
	finish("Failed", code)
}
