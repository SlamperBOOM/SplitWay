package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"splitway/internal/selfupdate"
	"splitway/internal/store"
)

const (
	releaseEndpoint = "https://api.github.com/repos/SlamperBOOM/SplitWay/releases/latest"
	presetEndpoint  = "https://raw.githubusercontent.com/SlamperBOOM/SplitWay/master/rules/presets/"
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
	if address == s.release {
		if err != nil {
			selfupdate.Failure("release_request", err)
		} else {
			selfupdate.Trace("release response", "http_status", res.StatusCode)
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &releaseFailure{}
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusRequestTimeout || res.StatusCode >= 500 ||
		(res.StatusCode == http.StatusForbidden && (res.Header.Get("Retry-After") != "" || res.Header.Get("X-RateLimit-Remaining") == "0")) {
		return nil, &releaseFailure{headers: res.Header}
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update source: %s", res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxUpdateBytes+1))
	if len(b) > maxUpdateBytes {
		return nil, fmt.Errorf("update response too large")
	}
	if err != nil {
		return nil, &releaseFailure{}
	}
	return b, nil
}

const (
	repositoryURL = "https://github.com/SlamperBOOM/SplitWay"
	releasePage   = repositoryURL + "/releases/tag/"
)

type ReleaseOffer struct {
	Version      string `json:"version"`
	URL          string `json:"url"`
	Downloadable bool   `json:"downloadable"`
}

func offerForVersion(current, version string) *ReleaseOffer {
	current, _, _ = strings.Cut(current, "-")
	if !selfupdate.Newer(version, current) {
		return nil
	}
	return &ReleaseOffer{Version: version, URL: releasePage + "v" + version}
}

func (s updateSource) latestRelease(ctx context.Context, current, skipped string) (result *ReleaseOffer, failure error) {
	defer func() {
		if failure != nil {
			selfupdate.Trace("release check failed")
		} else if result != nil {
			selfupdate.Trace("release offered", "version", result.Version, "downloadable", result.Downloadable)
		} else {
			selfupdate.Trace("no eligible release")
		}
	}()
	current, _, _ = strings.Cut(current, "-")
	if !selfupdate.Stable(current) {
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
		Assets     []releaseAsset `json:"assets"`
	}
	if err := json.Unmarshal(b, &release); err != nil {
		return nil, err
	}
	version, ok := strings.CutPrefix(release.Tag, "v")
	if !ok || !selfupdate.Stable(version) || release.Draft == nil || release.Prerelease == nil {
		return nil, fmt.Errorf("invalid release metadata")
	}
	if *release.Draft || *release.Prerelease {
		return nil, nil
	}
	if !strings.EqualFold(release.Page, releasePage+release.Tag) {
		return nil, fmt.Errorf("unexpected release page")
	}
	if selfupdate.Stable(skipped) && !selfupdate.Newer(version, skipped) {
		return nil, nil
	}
	offer := offerForVersion(current, version)
	if offer != nil {
		offer.Downloadable = hasUpdateAssets(release.Assets, selfupdate.PublicKey())
	}
	return offer, nil
}

type releaseState struct {
	download      downloadState
	recovered     bool
	restoreCancel context.CancelFunc
	manual        *ReleaseOffer
	request       sync.Mutex
	mu            sync.Mutex
	activation    *ReleaseOffer
	opened        *ReleaseOffer // most recent toast delivered to the dialog, even after "Later"
	cancel        context.CancelFunc
	offer         *ReleaseOffer
	later         bool   // hide the banner until the next successful scheduled check
	generation    uint64 // window opens, failed checks and manual requests do not advance it
}

func (r *releaseState) beginDownload(ctx context.Context, version string) (context.Context, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, offer := range []*ReleaseOffer{r.offer, r.manual, r.opened} {
		if offer != nil && offer.Version == version && offer.Downloadable {
			if child, ok := r.download.begin(ctx, version); ok {
				return child, nil
			}
			return nil, fmt.Errorf("update already in progress")
		}
	}
	return nil, fmt.Errorf("update unavailable")
}

// A transient error carries only the retry headers. Never forward a temporary
// URL or the response body to the WebView.
type releaseFailure struct {
	headers http.Header
}

func (*releaseFailure) Error() string { return "update source unavailable" }

func (f *releaseFailure) retryAfter(now time.Time) string {
	var until time.Time
	raw := f.headers.Get("Retry-After")
	if seconds, err := strconv.ParseUint(raw, 10, 32); err == nil {
		until = now.Add(time.Duration(seconds) * time.Second)
	} else if t, err := http.ParseTime(raw); err == nil {
		until = t
	}
	if f.headers.Get("X-RateLimit-Remaining") == "0" {
		if epoch, err := strconv.ParseInt(f.headers.Get("X-RateLimit-Reset"), 10, 64); err == nil && epoch > 0 && epoch <= 253402300799 {
			if t := time.Unix(epoch, 0); t.After(until) {
				until = t
			}
		}
	}
	if !until.After(now) {
		return ""
	}
	return until.UTC().Format(time.RFC3339Nano)
}

func releaseDue(set store.Settings, now time.Time) bool {
	if set.UpdateCheck != "on" {
		return false
	}
	last, _ := time.Parse(time.RFC3339, set.LastUpdateCheck)
	success, _ := time.Parse(time.RFC3339, set.LastUpdateSuccess)
	limit, _ := time.Parse(time.RFC3339, set.UpdateRetryAfter)
	if now.Before(limit) {
		return false
	}
	switch set.UpdateFailureCount {
	case 1:
		return !now.Before(last.Add(15 * time.Minute))
	case 2:
		return !now.Before(last.Add(time.Hour))
	}
	// A legacy or interrupted attempt with no failure streak is still a check,
	// but must not be recorded as a successful response.
	if success.After(last) {
		last = success
	}
	return last.IsZero() || !now.Before(last.Add(6*time.Hour))
}

func (r *releaseState) check(ctx context.Context, source updateSource, current string, clock func() time.Time,
	load func() (store.Settings, error), save func(store.Settings) (store.Settings, error)) bool {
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
	now := clock()
	if err != nil || !releaseDue(set, now) || ctx.Err() != nil {
		return false
	}
	set.LastUpdateCheck = now.UTC().Format(time.RFC3339Nano)
	set, err = save(set)
	if err != nil || set.UpdateCheck != "on" || ctx.Err() != nil {
		return false
	}
	offer, fetchErr := source.latestRelease(ctx, current, set.SkippedVersion)
	if ctx.Err() != nil || errors.Is(fetchErr, context.Canceled) {
		return false
	}
	finished := clock().UTC()
	if fetchErr != nil {
		var failure *releaseFailure
		if errors.As(fetchErr, &failure) {
			set.UpdateFailureCount = min(2, set.UpdateFailureCount+1)
			set.UpdateRetryAfter = failure.retryAfter(finished)
			_, _ = save(set)
		}
		return false
	}
	set.LastUpdateSuccess = finished.Format(time.RFC3339Nano)
	set.UpdateFailureCount = 0
	set.UpdateRetryAfter = ""
	set, err = save(set)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil || set.UpdateCheck != "on" || ctx.Err() != nil {
		return false
	}
	if offer != nil && selfupdate.Stable(set.SkippedVersion) && !selfupdate.Newer(offer.Version, set.SkippedVersion) {
		offer = nil
	}
	r.generation++
	r.later = false
	r.setOfferLocked(offer)
	return true
}

func (r *releaseState) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil {
		r.cancel()
	}
	r.disableAutoLocked()
	r.later = false
	r.offer = nil
}

var errCheckBusy = errors.New("release check already running")

func (r *releaseState) checkManually(ctx context.Context, source updateSource, current string) (*ReleaseOffer, error) {
	if !r.request.TryLock() {
		return nil, errCheckBusy
	}
	defer r.request.Unlock()
	offer, err := source.latestRelease(ctx, current, "")
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.manual = offer
	r.mu.Unlock()
	return offer, nil
}
