//go:build (linux && !android) || darwin

package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"splitway/internal/ipc"
	"splitway/internal/selfupdate"
	"splitway/internal/store"
)

// The WebView identifies a known offer by version. It cannot supply a URL,
// file name, digest, installer arguments or a local path.
const (
	actionDownload = "download"
	actionCancel   = "cancel"
	actionInstall  = "install"
)

func (v *VPN) UpdateProgress() UpdateProgress { return v.release.download.snapshot() }

func (v *VPN) emitUpdateProgress() {
	v.notify("release.progress", v.UpdateProgress())
}

// UpdateAction accepts just an action and the version shown in the UI.
func (v *VPN) UpdateAction(version, action string) error {
	switch action {
	case actionCancel:
		v.release.download.stop(version)
	case actionInstall:
		return v.installRelease(version)
	case actionDownload:
		src, err := releasePackages()
		if err != nil {
			return fmt.Errorf("update cache unavailable")
		}
		ctx, err := v.release.beginDownload(v.context(), version)
		if err != nil {
			return err
		}
		go v.release.download.run(ctx, src, clientVersion, version, v.emitUpdateProgress)
	default:
		return fmt.Errorf("unknown update action")
	}
	return nil
}

// Release returns the validated offer for a newly opened window.
func (v *VPN) Release() *ReleaseOffer {
	v.release.mu.Lock()
	defer v.release.mu.Unlock()
	return v.release.offer
}

// DismissRelease hides an offer, optionally recording the skipped version.
func (v *VPN) DismissRelease(version string, skip bool) error {
	v.release.mu.Lock()
	offer, opened, manual := v.release.offer, v.release.opened, v.release.manual
	v.release.mu.Unlock()
	if (offer == nil || offer.Version != version) && (opened == nil || opened.Version != version) &&
		(manual == nil || manual.Version != version) {
		return nil
	}
	if skip {
		set, err := v.GetSettings()
		if err != nil {
			return err
		}
		if !selfupdate.Stable(set.SkippedVersion) || selfupdate.Newer(version, set.SkippedVersion) {
			if _, err := v.SetSettings(ipc.SettingsParams{SkippedVersion: &version}); err != nil {
				return err
			}
		}
	}
	v.release.mu.Lock()
	if skip {
		v.release.download.stop(version)
	}
	if v.release.manual == manual && manual != nil && manual.Version == version {
		v.release.manual = nil
	}
	if current := v.release.offer; current != nil && current.Version == version {
		v.release.offer = nil
	}
	if opened != nil && opened.Version == version && v.release.opened == opened {
		v.release.opened = nil
	}
	v.release.mu.Unlock()
	v.notify("release.changed", nil)
	return nil
}

// OpenRelease opens the canonical GitHub page of the offered version.
func (v *VPN) OpenRelease(version string) error {
	offer := offerForVersion(clientVersion, version)
	if offer == nil || v.desktop.openURL == nil {
		return fmt.Errorf("invalid release version")
	}
	return v.desktop.openURL(offer.URL)
}

func (v *VPN) checkRelease(ctx context.Context) {
	// Patch only local scheduling state. Concurrent changes to user preferences
	// must survive a slow GitHub response.
	save := func(set store.Settings) (store.Settings, error) {
		return v.SetSettings(ipc.SettingsParams{
			LastUpdateCheck: &set.LastUpdateCheck, LastUpdateSuccess: &set.LastUpdateSuccess,
			UpdateFailureCount: &set.UpdateFailureCount, UpdateRetryAfter: &set.UpdateRetryAfter,
		})
	}
	if v.release.check(ctx, githubUpdates, clientVersion, time.Now, v.GetSettings, save) {
		v.notify("release.changed", nil)
	}
	v.prepareRelease(ctx)
}

func (v *VPN) prepareRelease(ctx context.Context) {
	set, err := v.GetSettings()
	if err != nil || ctx.Err() != nil || set.UpdateCheck != "on" {
		return
	}
	if autoEnabled(set) {
		src, err := releasePackages()
		if err == nil {
			if v.release.restoreDownload(ctx, src, clientVersion, set) {
				v.emitUpdateProgress()
				v.notify("release.changed", nil)
			}
			if child, version, ok := v.release.startAutomatic(ctx, set); ok {
				go func() {
					if prefs, err := v.GetSettings(); err != nil || !autoEnabled(prefs) {
						v.release.download.stopAutomatic()
					}
					v.release.download.run(child, src, clientVersion, version, v.emitUpdateProgress)
					// The offer may have changed while the old transfer was stopping.
					v.prepareRelease(ctx)
				}()
				return
			}
		}
	}
	v.notifyRelease(ctx)
}

// Report the current offer even on ticks that did not fetch a new version.
func (v *VPN) notifyRelease(ctx context.Context) {
	offer := v.Release()
	if offer == nil || ctx.Err() != nil {
		return
	}
	p := v.UpdateProgress()
	ready := p.Version == offer.Version && p.Phase == updateReady
	if p.Version == offer.Version && (p.Phase == updateChecking || p.Phase == updateDownloading) {
		return
	}
	key := offer.Version
	if ready {
		key += "/ready"
	}
	set, err := v.GetSettings()
	if err != nil || !set.AllowsNotification(store.NotifyUpdate) || v.desktop.releaseNotice == nil {
		return
	}
	v.release.mu.Lock()
	if v.release.notified == key {
		v.release.mu.Unlock()
		return
	}
	v.release.notified = key
	v.release.mu.Unlock()
	msg := "SplitWay " + offer.Version + " is available."
	if ready {
		msg = "SplitWay " + offer.Version + " is ready to install."
	}
	if language(set) == "ru" {
		msg = "Доступен SplitWay " + offer.Version + "."
		if ready {
			msg = "Можно установить SplitWay " + offer.Version + "."
		}
	}
	if v.desktop.releaseNotice(msg, func() {
		if v.release.activateVersion(offer.Version, clientVersion) {
			v.notify("release.opened", nil)
		}
	}) != nil {
		v.logEvent("update notification unavailable")
	}
}

func (v *VPN) maintainReleases() {
	ctx := v.context()
	timer := time.NewTicker(5 * time.Minute)
	defer timer.Stop()
	defer v.release.download.shutdown()
	for {
		v.checkRelease(ctx)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-v.releaseWake:
			v.notify("release.changed", nil)
		}
	}
}

// CheckReleaseNow is a one-off check initiated in Settings.
func (v *VPN) CheckReleaseNow() (*ReleaseOffer, error) {
	offer, err := v.release.checkManually(v.context(), githubUpdates, clientVersion)
	if errors.Is(err, errCheckBusy) {
		return nil, ipc.Errorf("UPDATE_CHECK_BUSY", "An update check is already running. Try again shortly.")
	}
	if err != nil {
		return nil, ipc.Errorf("UPDATE_CHECK_FAILED", "Could not check for updates.")
	}
	return offer, nil
}

func (r *releaseState) activateVersion(version, current string) bool {
	offer := offerForVersion(current, version)
	if offer == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	// The toast carries no authority to authorize a download.
	for _, known := range []*ReleaseOffer{r.offer, r.manual, r.opened} {
		if known != nil && known.Version == version && known.Downloadable {
			offer.Downloadable = true
			break
		}
	}
	r.activation = offer
	return true
}

func (r *releaseState) takeActivation() *ReleaseOffer {
	r.mu.Lock()
	defer r.mu.Unlock()
	offer := r.activation
	if offer != nil {
		r.opened = offer
		r.activation = nil
	}
	return offer
}

// TakeReleaseActivation delivers the clicked release even if activation preceded WebView startup.
func (v *VPN) TakeReleaseActivation() *ReleaseOffer { return v.release.takeActivation() }
