//go:build (linux && !android) || darwin

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"

	"sync"
	"time"

	"splitway/internal/platform/linux"
)

type Link struct {
	Blocked bool   `json:"blocked,omitempty"`
	Up      bool   `json:"up"`
	Reason  string `json:"reason,omitempty"`
}

type Operation struct {
	Kind     string `json:"kind"`
	Revision uint64 `json:"revision"`
}

type ErrorInfo struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Status struct {
	TrafficEpoch string     `json:"trafficEpoch,omitempty"`
	SampledAt    string     `json:"sampledAt,omitempty"`
	State        string     `json:"state"`
	ProfileID    string     `json:"profileId,omitempty"`
	StartedAt    string     `json:"startedAt,omitempty"`
	TrafficState string     `json:"trafficState"`
	BytesUp      uint64     `json:"bytesUp"`
	BytesDown    uint64     `json:"bytesDown"`
	Attempt      int        `json:"attempt"`
	LastError    *ErrorInfo `json:"lastError,omitempty"`
}

func idle() Status { return Status{State: "Disconnected", TrafficState: "unavailable"} }

// VPN preserves main.VPN, the Wails bridge consumed by both desktop platforms.
// The credential prompt can take several seconds. Never hold the session lock over it.
type VPN struct {
	relayLookup     func(context.Context, string, string) ([]netip.Addr, error)
	lookupConnected func(context.Context, string) ([]netip.Addr, error)
	release         releaseState
	releaseWake     chan struct{}
	installing      bool
	refreshTray     chan struct{}
	lastState       string
	log             diagnostics

	desktop      desktopIO
	dismissed    map[[32]byte]struct{}
	shareMu      sync.Mutex
	pendingShare pendingShare
	backupPath   string

	catalogInit   sync.Once
	presetUpdates presetUpdateState
	edits         chan struct{}
	nextID        string
	finished      chan struct{}
	delayMS       int64
	pause         func(int) time.Duration

	ctx    context.Context
	dial   func(context.Context) (net.Conn, error)
	emit   func(string, any)
	dataMu sync.Mutex
	lib    *library
	mu     sync.Mutex
	stop   context.CancelFunc
	op     Operation
	status Status
}

var errBusy = errors.New("LINUX_BUSY: Disconnect first")

const (
	desktopName = "SplitWay"
	desktopID   = "com.splitway.SplitWay"
)

var clientVersion = "0.2.0-linux-beta5"

func (v *VPN) AppVersion() string   { return clientVersion }
func (v *VPN) Status() Status       { v.mu.Lock(); defer v.mu.Unlock(); return v.status }
func (v *VPN) Operation() Operation { v.mu.Lock(); defer v.mu.Unlock(); return v.op }
func (v *VPN) Link() Link {
	down := Link{Reason: "unavailable"}
	c, err := v.dial(v.context())
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			down.Reason = "access"
		}
		return down
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(linux.Handshake))
	var reply linux.Reply
	if json.NewEncoder(c).Encode(linux.Request{Action: "ping"}) != nil || json.NewDecoder(c).Decode(&reply) != nil || reply.State != "Ready" {
		return down
	}
	return Link{Up: true, Blocked: reply.Blocked && !v.editingBlocked()}
}

func (v *VPN) UnlockNetwork() error {
	if v.editingBlocked() {
		return errBusy
	}
	return v.releaseLock()
}
func (v *VPN) releaseLock() error {
	c, err := v.dial(v.context())
	if err != nil {
		return errors.New("SERVICE_NOT_RUNNING: The VPN service is not running")
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	var reply linux.Reply
	if json.NewEncoder(c).Encode(linux.Request{Action: "unlock"}) != nil || json.NewDecoder(c).Decode(&reply) != nil || reply.State != "Ready" {
		if reply.Code == "LINUX_LOCKED" {
			return linux.ErrLocked
		}
		return linux.ErrFirewall
	}
	v.notify("service.link", Link{Up: true})
	return nil
}

func (v *VPN) monitor() {
	ticker := time.NewTicker(linux.Heartbeat)
	defer ticker.Stop()
	var last Link
	for {
		select {
		case <-v.ctx.Done():
			return
		case <-ticker.C:
			current := v.Link()
			if last != current {
				v.notify("service.link", current)
				last = current
			}
		}
	}
}

// All transitions and their events are ordered by mu. A delayed connect
// acknowledgement cannot overwrite a user's disconnect.
func (v *VPN) publish(kind string) {
	v.transitionNotice()
	v.op = Operation{Kind: kind, Revision: v.op.Revision + 1}
	v.notify("session.state", struct {
		Status
		Error *ErrorInfo `json:"error,omitempty"`
	}{v.status, v.status.LastError})
	v.notify("session.operation", v.op)
}
