//go:build (linux && !android) || darwin

package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"splitway/internal/store"
)

type diagnostics struct {
	mu      sync.Mutex
	entries []string
}

// Keep a bounded, typed log. No WebView parameters, raw errors, keyring
// output, server names, local paths or engine output are recorded.
func (v *VPN) logEvent(event string) {
	v.log.mu.Lock()
	defer v.log.mu.Unlock()
	if n := len(v.log.entries); n == 200 {
		copy(v.log.entries, v.log.entries[1:])
		v.log.entries = v.log.entries[:n-1]
	}
	v.log.entries = append(v.log.entries, time.Now().UTC().Format(time.RFC3339)+" "+event)
}
func (v *VPN) ExportLogs() string {
	s := v.Status()
	v.log.mu.Lock()
	defer v.log.mu.Unlock()
	return fmt.Sprintf("SplitWay %s\nState %s\n%s\n", v.AppVersion(), s.State, strings.Join(v.log.entries, "\n"))
}
func language(s store.Settings) string {
	if s.Language == "ru" || s.Language != "en" && strings.HasPrefix(strings.ToLower(os.Getenv("LANG")), "ru") {
		return "ru"
	}
	return "en"
}
func (v *VPN) SendSampleNotification() error {
	settings, e := v.GetSettings()
	if e != nil {
		return e
	}
	text := "Desktop notifications are working."
	if language(settings) == "ru" {
		text = "Уведомления SplitWay работают."
	}
	if v.desktop.notify == nil || v.desktop.notify("SplitWay", text) != nil {
		return errors.New("NOTIFICATION_FAILED: Desktop notification service unavailable")
	}
	return nil
}
func (v *VPN) notice(category store.NotificationCategory, en, ru string) {
	v.deliverNotice(category, en, ru, category == store.NotifyDisconnected || category == store.NotifyConnected)
}
func (v *VPN) deliverNotice(category store.NotificationCategory, en, ru string, backgroundOnly bool) {
	if v.desktop.notify == nil {
		return
	}
	go func() {
		if backgroundOnly && v.desktop.active != nil && v.desktop.active() {
			return
		}
		set, e := v.GetSettings()
		if e != nil || !set.AllowsNotification(category) {
			return
		}
		if language(set) == "ru" {
			en = ru
		}
		if v.desktop.notify("SplitWay", en) != nil {
			v.logEvent("notification unavailable")
		}
	}()
}

func (v *VPN) changed() {
	select {
	case v.refreshTray <- struct{}{}:
	default:
	}
}
func (v *VPN) transitionNotice() {
	s := v.status.State
	code := ""
	if v.status.LastError != nil {
		code = " " + v.status.LastError.Code
	}
	if s == v.lastState {
		return
	}
	previous := v.lastState
	v.lastState = s
	v.logEvent("session " + s + code)
	switch s {
	case "Connected":
		if previous == "Reconnecting" {
			v.deliverNotice(store.NotifyConnected, "VPN connection restored.", "Связь с VPN восстановлена.", false)
		} else {
			v.notice(store.NotifyConnected, "VPN connected.", "VPN подключён.")
		}
	case "Reconnecting":
		if code != "" && code != " POLICY_RELOAD" {
			v.notice(store.NotifyError, "Connection lost. Reconnecting…", "Связь прервалась. Восстанавливаем подключение…")
		}
	case "Failed":
		v.notice(store.NotifyError, "VPN connection failed. Check Status.", "Не удалось подключиться к VPN. Откройте вкладку «Состояние».")
	case "Disconnected":
		if previous != "" {
			v.notice(store.NotifyDisconnected, "VPN disconnected.", "VPN отключён.")
		}
	}
}
