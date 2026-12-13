package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"splitway/internal/ipc"
	"splitway/internal/store"
)

const (
	releaseEndpoint = "https://api.github.com/repos/SlamperBOOM/SplitWay/releases/latest"
	presetEndpoint  = "https://raw.githubusercontent.com/SlamperBOOM/SplitWay/master/rules/presets/"
	updateInterval  = 24 * time.Hour
	maxUpdateBytes  = 1 << 20
)

type updateSource struct {
	release, presets string
	client           *http.Client
}

var githubUpdates = newUpdateSource(releaseEndpoint, presetEndpoint)

func newUpdateSource(release, presets string) updateSource {
	return updateSource{release, presets, &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			origin := via[0].URL
			if len(via) >= 5 || req.URL.Scheme != origin.Scheme || req.URL.Host != origin.Host || req.URL.User != nil {
				return fmt.Errorf("unexpected update redirect")
			}
			return nil
		},
	}}
}

func (s updateSource) get(ctx context.Context, address string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	res, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update source: %s", res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxUpdateBytes+1))
	if len(b) > maxUpdateBytes {
		return nil, fmt.Errorf("update response too large")
	}
	return b, err
}

const (
	repositoryURL         = "https://github.com/SlamperBOOM/SplitWay"
	releasePage           = repositoryURL + "/releases/tag/"
	releaseNotificationID = "cvpn-update"
)

var stableVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

type ReleaseOffer struct {
	Version string `json:"version"`
	URL     string `json:"url"`
}

func newerVersion(a, b string) bool {
	return slices.CompareFunc(strings.Split(a, "."), strings.Split(b, "."), func(x, y string) int {
		if len(x) != len(y) {
			return len(x) - len(y)
		}
		return strings.Compare(x, y)
	}) > 0
}

func offerForVersion(current, version string) *ReleaseOffer {
	current, _, _ = strings.Cut(current, "-")
	if !stableVersion.MatchString(current) || !stableVersion.MatchString(version) || !newerVersion(version, current) {
		return nil
	}
	return &ReleaseOffer{Version: version, URL: releasePage + "v" + version}
}

func (s updateSource) latestRelease(ctx context.Context, current, skipped string) (*ReleaseOffer, error) {
	current, _, _ = strings.Cut(current, "-")
	if !stableVersion.MatchString(current) {
		return nil, nil
	}
	b, err := s.get(ctx, s.release)
	if err != nil {
		return nil, err
	}
	var release struct {
		Tag        string `json:"tag_name"`
		Page       string `json:"html_url"`
		Draft      *bool
		Prerelease *bool
	}
	if err := json.Unmarshal(b, &release); err != nil {
		return nil, err
	}
	version, ok := strings.CutPrefix(release.Tag, "v")
	if !ok || !stableVersion.MatchString(version) || release.Draft == nil || release.Prerelease == nil {
		return nil, fmt.Errorf("invalid release metadata")
	}
	if *release.Draft || *release.Prerelease {
		return nil, nil
	}
	if !strings.EqualFold(release.Page, releasePage+release.Tag) {
		return nil, fmt.Errorf("unexpected release page")
	}
	if stableVersion.MatchString(skipped) && !newerVersion(version, skipped) {
		return nil, nil
	}
	return offerForVersion(current, version), nil
}

type releaseState struct {
	request    sync.Mutex
	mu         sync.Mutex
	activation *ReleaseOffer
	opened     *ReleaseOffer // most recent toast delivered to the dialog, even after "Later"
	cancel     context.CancelFunc
	offer      *ReleaseOffer
	notified   map[string]bool
	sending    bool
}

func (r *releaseState) check(ctx context.Context, source updateSource, current string, now time.Time,
	load func() (store.Settings, error), stamp func(string) (store.Settings, error)) bool {
	if !r.request.TryLock() {
		return false
	}
	defer r.request.Unlock()
	r.mu.Lock()
	ctx, cancel := context.WithCancel(ctx)
	r.cancel = cancel
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		cancel()
		r.cancel = nil
	}()
	set, err := load()
	last, _ := time.Parse(time.RFC3339, set.LastUpdateCheck)
	if err != nil || set.UpdateCheck != "on" || now.Before(last.Add(updateInterval)) || ctx.Err() != nil {
		return false
	}
	set, err = stamp(now.UTC().Format(time.RFC3339Nano))
	if err != nil || set.UpdateCheck != "on" || ctx.Err() != nil {
		return false
	}
	offer, err := source.latestRelease(ctx, current, set.SkippedVersion)
	if err != nil {
		return false
	}
	set, err = load()
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil || set.UpdateCheck != "on" || ctx.Err() != nil {
		return false
	}
	if offer != nil && stableVersion.MatchString(set.SkippedVersion) && !newerVersion(offer.Version, set.SkippedVersion) {
		offer = nil
	}
	r.offer = offer
	return true
}

func (r *releaseState) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil {
		r.cancel()
	}
	r.offer = nil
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
	offer, opened := v.release.offer, v.release.opened
	v.release.mu.Unlock()
	if (offer == nil || offer.Version != version) && (opened == nil || opened.Version != version) {
		return nil
	}
	if skip {
		set, err := v.GetSettings()
		if err != nil {
			return err
		}
		if !stableVersion.MatchString(set.SkippedVersion) || newerVersion(version, set.SkippedVersion) {
			if _, err := v.SetSettings(ipc.SettingsParams{SkippedVersion: &version}); err != nil {
				return err
			}
		}
	}
	v.release.mu.Lock()
	if current := v.release.offer; current != nil && current.Version == version {
		v.release.offer = nil
	}
	if opened != nil && opened.Version == version && v.release.opened == opened {
		v.release.opened = nil
	}
	v.release.mu.Unlock()
	v.app.Event.Emit("release.changed")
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
	stamp := func(at string) (store.Settings, error) {
		return v.SetSettings(ipc.SettingsParams{LastUpdateCheck: &at})
	}
	if v.release.check(ctx, githubUpdates, clientVersion, time.Now(), v.GetSettings, stamp) {
		v.app.Event.Emit("release.changed")
	}
	// A failed local send can retry on the next tick without another request to GitHub.
	// "Later", skipping a version or turning checks off removes the pending offer.
	s := v.Snapshot()
	if ctx.Err() != nil || !s.Link.Up || s.Settings.UpdateCheck != "on" || s.Settings.MuteNotifications {
		return
	}
	r := &v.release
	r.mu.Lock()
	offer := r.offer
	if offer == nil || r.sending || r.notified[offer.Version] {
		r.mu.Unlock()
		return
	}
	r.sending = true
	r.mu.Unlock()
	err := v.sendNotification(notifications.NotificationOptions{
		ID:    releaseNotificationID,
		Title: tr(uiLang(s.Settings.Language), "update.available", offer.Version),
		Data:  map[string]any{"version": offer.Version},
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sending = false
	if err == nil {
		if r.notified == nil {
			r.notified = make(map[string]bool)
		}
		r.notified[offer.Version] = true
	}
}

func (r *releaseState) checkManually(ctx context.Context, source updateSource, current string) (*ReleaseOffer, error) {
	if !r.request.TryLock() {
		return nil, ipc.Errorf("UPDATE_CHECK_BUSY", "An update check is already running. Try again shortly.")
	}
	defer r.request.Unlock()
	offer, err := source.latestRelease(ctx, current, "")
	if err != nil {
		return nil, ipc.Errorf("UPDATE_CHECK_FAILED", "Could not check for updates.")
	}
	return offer, nil
}

// CheckReleaseNow is a one-off check initiated in Settings.
func (v *VPN) CheckReleaseNow() (*ReleaseOffer, error) {
	return v.release.checkManually(context.Background(), githubUpdates, clientVersion)
}

func (r *releaseState) activateNotification(result notifications.NotificationResult, current string) bool {
	if result.Error != nil || result.Response.ID != releaseNotificationID {
		return false
	}
	version, _ := result.Response.UserInfo["version"].(string)
	offer := offerForVersion(current, version)
	if offer == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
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
