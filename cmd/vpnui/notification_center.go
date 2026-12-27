package main

import (
	"encoding/json"
	"sync/atomic"

	"splitway/internal/ipc"
	"splitway/internal/store"
)

// The sources report facts. Only the center decides whether an optional
// system notification is due. Window events are state, never subject to mute.
type notificationCenter struct {
	snapshot     func() Snapshot
	windowActive func() bool
	system       func(Note) error
	ui           func(name string, data ...any)
	refreshTray  func()

	sending  atomic.Bool
	notified map[releaseNotice]uint64
}

type releaseNotice struct {
	version string
	kind    notificationKind
}

type notificationKind uint8

const (
	noticeConnected notificationKind = iota + 1
	noticeDisconnected
	noticeLost
	noticeRestored
	noticeFailed
	noticeFailover
	noticeTrayFailed
	noticeUpdateAvailable
	noticeUpdateReady
	noticeSample
)

// Event data stays local to the GUI. Only the system adapter builds a native payload.
type notificationEvent struct {
	kind          notificationKind
	version       string
	from, to      string
	code, message string
	action        string
	blocked       bool
}

func (c *notificationCenter) sessionChanged(prev, next Snapshot) {
	e, ok := sessionNotification(prev, next)
	if !ok || next.Settings.MuteNotifications {
		return
	}
	// A later blur must not replay a normal connection or disconnection.
	if (e.kind == noticeConnected || e.kind == noticeDisconnected) && c.windowActive != nil && c.windowActive() {
		return
	}
	c.deliver(e, c.snapshot().Settings)
}

func (c *notificationCenter) trayFailed(action string, err error) {
	e := notificationEvent{kind: noticeTrayFailed, action: action, message: err.Error()}
	c.deliver(e, c.snapshot().Settings)
}

// Reserve before sampling the offer. A slow publisher cannot overtake the
// next tick and report "available" after "ready". Only the publisher holding
// this reservation accesses notified. No release lock is held during I/O.
func (c *notificationCenter) releaseStatus(current func() (string, UpdateProgress, uint64)) {
	if c.snapshot == nil || !c.sending.CompareAndSwap(false, true) {
		return
	}
	defer c.sending.Store(false)
	s := c.snapshot()
	if !s.Link.Up || s.Settings.UpdateCheck != "on" {
		return
	}
	version, progress, generation := current()
	if version == "" {
		return
	}
	kind := noticeUpdateAvailable
	if progress.Version == version {
		switch progress.Phase {
		case updateChecking, updateDownloading, updateInstalling, updateCancelled, "installed", "reboot", "installFailed", "installCancelled":
			return
		case updateReady:
			kind = noticeUpdateReady
			generation = 0 // a verified package needs only one ready notification
		}
	}
	key := releaseNotice{version, kind}
	if last, ok := c.notified[key]; ok && last == generation {
		return
	}
	// Filtered and failed submissions remain retryable without another download.
	if c.deliver(notificationEvent{kind: kind, version: version}, s.Settings) {
		if c.notified == nil {
			c.notified = make(map[releaseNotice]uint64)
		}
		c.notified[key] = generation
	}
}

func (c *notificationCenter) deliver(e notificationEvent, set store.Settings) bool {
	var category store.NotificationCategory
	switch e.kind {
	case noticeConnected, noticeRestored:
		category = store.NotifyConnected
	case noticeDisconnected:
		category = store.NotifyDisconnected
	case noticeLost, noticeFailed, noticeTrayFailed:
		category = store.NotifyError
	case noticeFailover:
		category = store.NotifyFailover
	case noticeUpdateAvailable, noticeUpdateReady:
		category = store.NotifyUpdate
	default:
		return false
	}
	if !set.AllowsNotification(category) || c.system == nil {
		return false
	}
	return c.system(e.render(uiLang(set.Language))) == nil
}

// A user-requested sample ignores individual categories, but respects global
// mute and reports submission errors to the existing Settings control.
func (c *notificationCenter) sample(set store.Settings) error {
	if set.MuteNotifications {
		return ipc.Errorf("NOTIFICATIONS_MUTED", "Turn on notifications in SplitWay first.")
	}
	if c.system == nil {
		return ipc.Errorf("NOTIFICATION_FAILED", "The notification service is unavailable.")
	}
	return c.system(notificationEvent{kind: noticeSample}.render(uiLang(set.Language)))
}

// Preserve the WebView contract, including raw service payloads and events
// with no arguments. A system failure cannot mask a state change in the UI.
func (c *notificationCenter) emit(name string, data ...any) {
	if c.ui != nil {
		c.ui(name, data...)
	}
}

func (c *notificationCenter) serviceEvent(name string, data json.RawMessage) {
	c.emit(name, data)
}

func (c *notificationCenter) releaseChanged() {
	c.emit("release.changed")
	if c.refreshTray != nil {
		c.refreshTray()
	}
}

func (c *notificationCenter) linkChanged(link Link)            { c.emit("service.link", link) }
func (c *notificationCenter) operationChanged(op Operation)    { c.emit("session.operation", op) }
func (c *notificationCenter) releaseOpened()                   { c.emit("release.opened") }
func (c *notificationCenter) releaseProgress(p UpdateProgress) { c.emit("release.progress", p) }
