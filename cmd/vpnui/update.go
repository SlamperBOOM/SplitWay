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
	v.notices.releaseProgress(v.UpdateProgress())
}

// UpdateAction accepts just an action and the version shown in the UI.
func (v *VPN) UpdateAction(version, action string) error {
	switch action {
	case actionCancel:
		v.release.download.stop(version)
	case actionInstall:
		gui := installedUI()
		if gui == "" || v.windowActive == nil || !v.windowActive() || !v.release.download.startInstall(version) {
			return fmt.Errorf("update not ready for installation")
		}
		v.emitUpdateProgress()
		go func() {
			code := runUpdateHelper(gui, clientVersion, version)
			v.release.download.installResult(version, code)
			v.emitUpdateProgress()
		}()
	case actionDownload:
		src, err := releasePackages()
		if err != nil {
			return fmt.Errorf("update cache unavailable")
		}
		ctx, err := v.release.beginDownload(context.Background(), version)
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
	if v.release.later {
		return nil
	}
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
		if a := v.release.activation; a != nil && a.Version == version {
			v.release.activation = nil
		}
	}
	if v.release.manual == manual && manual != nil && manual.Version == version {
		v.release.manual = nil
	}
	if current := v.release.offer; current != nil && current.Version == version {
		v.release.later = !skip
		if skip {
			v.release.offer = nil
		}
	}
	if opened != nil && opened.Version == version && v.release.opened == opened {
		v.release.opened = nil
	}
	v.release.mu.Unlock()
	v.notices.releaseChanged()
	return nil
}

// AppVersion reports the running UI build even when the VPN service is offline.
func (*VPN) AppVersion() string { return clientVersion }

// OpenRepository opens the project's fixed URL in the default browser.
func (v *VPN) OpenRepository() error { return v.app.Browser.OpenURL(repositoryURL) }

// OpenRelease opens the canonical GitHub page of the offered version.
func (v *VPN) OpenRelease(version string) error {
	offer := offerForVersion(clientVersion, version)
	if offer == nil {
		return fmt.Errorf("invalid release version")
	}
	return v.app.Browser.OpenURL(offer.URL)
}

func (v *VPN) checkRelease(ctx context.Context) {
	if !v.Snapshot().Link.Up {
		return
	}
	// Patch only local scheduling state. Concurrent changes to user preferences
	// must survive a slow GitHub response.
	save := func(set store.Settings) (store.Settings, error) {
		return v.SetSettings(ipc.SettingsParams{
			LastUpdateCheck: &set.LastUpdateCheck, LastUpdateSuccess: &set.LastUpdateSuccess,
			UpdateFailureCount: &set.UpdateFailureCount, UpdateRetryAfter: &set.UpdateRetryAfter,
		})
	}
	if v.release.check(ctx, githubUpdates, clientVersion, time.Now, v.GetSettings, save) {
		v.notices.releaseChanged()
	}
	v.prepareRelease(ctx)
}

func (v *VPN) prepareRelease(ctx context.Context) {
	s := v.Snapshot()
	if ctx.Err() != nil || !s.Link.Up || s.Settings.UpdateCheck != "on" {
		return
	}
	if autoEnabled(s.Settings) {
		src, err := releasePackages()
		if err == nil {
			if v.release.restoreDownload(ctx, src, clientVersion, s.Settings) {
				v.emitUpdateProgress()
				v.notices.releaseChanged()
			}
			if child, version, ok := v.release.startAutomatic(ctx, v.Snapshot().Settings); ok {
				go func() {
					if !autoEnabled(v.Snapshot().Settings) {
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
	v.notices.releaseStatus(func() (string, UpdateProgress, uint64) {
		r := &v.release
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.offer == nil || r.later || ctx.Err() != nil {
			return "", UpdateProgress{}, 0
		}
		return r.offer.Version, r.download.snapshot(), r.generation
	})
}

// CheckReleaseNow is a one-off check initiated in Settings.
func (v *VPN) CheckReleaseNow() (*ReleaseOffer, error) {
	offer, err := v.release.checkManually(context.Background(), githubUpdates, clientVersion)
	if errors.Is(err, errCheckBusy) {
		return nil, ipc.Errorf("UPDATE_CHECK_BUSY", "An update check is already running. Try again shortly.")
	}
	if err != nil {
		return nil, ipc.Errorf("UPDATE_CHECK_FAILED", "Could not check for updates.")
	}
	return offer, nil
}

// A menu callback may outlive its offer. Never download a different release
// in response to a stale click, and never install from the tray.
func (v *VPN) openTrayRelease(version string, start func(string, string) error) bool {
	r := &v.release
	r.mu.Lock()
	if r.offer == nil || r.offer.Version != version {
		r.mu.Unlock()
		return false
	}
	offer := *r.offer
	r.mu.Unlock()

	if offer.Downloadable && !v.UpdateProgress().inProgressOrReady(version) {
		if err := start(version, actionDownload); err != nil && !v.UpdateProgress().inProgressOrReady(version) {
			// Cache unavailable or a different transfer owns the download slot.
			// Keep the canonical link, never expose internal error details.
			offer.Downloadable = false
		}
	}
	r.mu.Lock()
	if r.offer == nil || r.offer.Version != version {
		r.mu.Unlock()
		return false
	}
	r.later = false
	r.activation = &offer
	r.mu.Unlock()
	v.notices.releaseChanged()
	return true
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

func (r *releaseState) takeActivation(s Snapshot) *ReleaseOffer {
	r.mu.Lock()
	defer r.mu.Unlock()
	offer := r.activation
	// A toast can outlive a skip across a restart. Wait for persisted
	// preferences unless we already have the validated offer in this process.
	if offer == nil || (!s.synced && r.offer == nil) {
		return nil
	}
	r.activation = nil
	if skipped := s.Settings.SkippedVersion; selfupdate.Stable(skipped) && !selfupdate.Newer(offer.Version, skipped) {
		return nil
	}
	r.opened = offer
	return offer
}

// TakeReleaseActivation delivers the clicked release even if activation preceded WebView startup.
func (v *VPN) TakeReleaseActivation() *ReleaseOffer {
	return v.release.takeActivation(v.Snapshot())
}
