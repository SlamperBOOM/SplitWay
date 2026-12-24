//go:build (linux && !android) || darwin

package main

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"splitway/internal/selfupdate"
)

// UpdateProgress is safe to send to the WebView. Paths, URLs and internal
// errors (which may include temporary credentials) stay out of the event.
type UpdateProgress struct {
	Version string `json:"version"`
	Phase   string `json:"phase"`
	Bytes   int64  `json:"bytes"`
	Total   int64  `json:"total"`
}

const (
	updateChecking    = "checking"
	updateDownloading = "downloading"
	updateReady       = "ready"
	updateInstalling  = "installing"
	updateFailed      = "failed"
	updateCancelled   = "cancelled"
)

type downloadState struct {
	mu         sync.Mutex
	progress   UpdateProgress
	cancel     context.CancelFunc
	background bool
	closed     bool
}

func (d *downloadState) snapshot() UpdateProgress {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.progress
}

func (d *downloadState) begin(ctx context.Context, version string) (context.Context, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.beginLocked(ctx, version, false)
}

func (d *downloadState) beginLocked(ctx context.Context, version string, background bool) (context.Context, bool) {
	if d.closed || d.cancel != nil || d.progress.Phase == updateInstalling {
		return nil, false
	}
	ctx, d.cancel = context.WithCancel(ctx)
	d.background = background
	d.progress = UpdateProgress{Version: version, Phase: updateChecking}
	return ctx, true
}

func (d *downloadState) stop(version string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cancel != nil && d.progress.Version == version {
		d.cancel()
	}
}

func (d *downloadState) finish(ctx context.Context, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case ctx.Err() != nil:
		d.progress.Phase = updateCancelled
	case err != nil:
		d.progress.Phase = updateFailed
	default:
		d.progress.Phase = updateReady
	}
	d.cancel()
	d.cancel = nil
}

type packageSource struct {
	key       ed25519.PublicKey
	cache     string
	transport http.RoundTripper
}

func (s packageSource) open(ctx context.Context, version, file string) (io.ReadCloser, error) {
	root := "https://github.com/SlamperBOOM/SplitWay/releases/download/v"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, root+version+"/"+file, nil)
	if err != nil {
		return nil, errors.New("invalid update request")
	}
	req.Header.Set("Accept-Encoding", "identity")
	client := http.Client{Transport: s.transport, Timeout: 10 * time.Minute, CheckRedirect: func(req *http.Request, prev []*http.Request) error {
		u := req.URL
		if len(prev) > 3 || u.Scheme != "https" || u.User != nil ||
			(u.Host != "release-assets.githubusercontent.com" && u.Host != "objects.githubusercontent.com") {
			return errors.New("untrusted redirect")
		}
		return nil
	}}
	res, err := client.Do(req)
	if err != nil {
		// An http.Client error can contain the signed redirect URL.
		return nil, errors.New("update request failed")
	}
	if res.StatusCode != http.StatusOK {
		_ = res.Body.Close()
		return nil, errors.New("release asset unavailable")
	}
	return res.Body, nil
}

func (s packageSource) metadata(ctx context.Context, version, file string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	body, err := s.open(ctx, version, file)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errors.New("invalid update metadata")
	}
	return data, nil
}

func (s packageSource) fetch(ctx context.Context, current, version string, progress func(int64, int64)) error {
	if !linuxUpgrade(version, current) || len(s.key) != ed25519.PublicKeySize {
		return errors.New("unavailable update")
	}
	data, err := s.metadata(ctx, version, selfupdate.DebianManifest, selfupdate.MaxManifest)
	if err != nil {
		return err
	}
	sig, err := s.metadata(ctx, version, selfupdate.DebianManifest+".sig", ed25519.SignatureSize)
	if err != nil {
		return err
	}
	m, err := selfupdate.VerifyDebian(s.key, data, sig, version)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.cache, 0700); err != nil {
		return err
	}
	cache, err := os.OpenRoot(s.cache)
	if err != nil {
		return err
	}
	defer cache.Close()
	if err := cache.MkdirAll(version, 0700); err != nil {
		return err
	}
	dir, err := cache.OpenRoot(version)
	if err != nil {
		return err
	}
	defer dir.Close()

	if !cachedPackage(ctx, dir, m) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := dir.Remove(m.File); err != nil && !os.IsNotExist(err) {
			return err
		}
		if err := s.download(ctx, dir, m, progress); err != nil {
			return err
		}
	}
	// The helper must be able to authenticate the local file again even if
	// the network is unavailable at the time of the confirmed restart.
	for name, bytes := range map[string][]byte{selfupdate.DebianManifest: data, selfupdate.DebianManifest + ".sig": sig} {
		if err := saveMetadata(dir, name, bytes); err != nil {
			return err
		}
	}
	progress(m.Size, m.Size)
	return ctx.Err()
}

func saveMetadata(dir *os.Root, name string, data []byte) error {
	if err := dir.Remove(name); err != nil && !os.IsNotExist(err) {
		return err
	}
	f, err := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	err = errors.Join(err, f.Close())
	if err != nil {
		_ = dir.Remove(name)
	}
	return err
}

func cachedPackage(ctx context.Context, dir *os.Root, m selfupdate.Manifest) bool {
	info, err := dir.Lstat(m.File)
	if err != nil || !info.Mode().IsRegular() || info.Size() != m.Size {
		return false
	}
	f, err := dir.Open(m.File)
	if err != nil {
		return false
	}
	defer f.Close()
	return selfupdate.CopyVerified(ctx, f, io.Discard, m, nil) == nil
}

func (s packageSource) download(ctx context.Context, dir *os.Root, m selfupdate.Manifest, progress func(int64, int64)) error {
	body, err := s.open(ctx, m.Version, m.File)
	if err != nil {
		return err
	}
	defer body.Close()
	part := m.File + ".part"
	// Clean up an interrupted transfer from a previous run.
	if err := dir.Remove(part); err != nil && !os.IsNotExist(err) {
		return err
	}
	f, err := dir.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	progress(0, m.Size)
	err = selfupdate.CopyVerified(ctx, body, f, m, progress)
	if err = errors.Join(err, f.Close(), ctx.Err()); err == nil {
		err = dir.Rename(part, m.File)
	}
	if err != nil {
		return errors.Join(err, dir.Remove(part))
	}
	return nil
}

func releasePackages() (packageSource, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return packageSource{}, err
	}
	return packageSource{key: selfupdate.PublicKey(), cache: filepath.Join(cache, "splitway", "updates")}, nil
}

type releaseAsset struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

func hasUpdateAssets(assets []releaseAsset, key ed25519.PublicKey, version string) bool {
	if len(key) != ed25519.PublicKeySize {
		return false
	}
	var installer, manifest, signature bool
	for _, asset := range assets {
		if asset.State != "uploaded" {
			continue
		}
		switch asset.Name {
		case selfupdate.DebianFile(version):
			installer = true
		case selfupdate.DebianManifest:
			manifest = true
		case selfupdate.DebianManifest + ".sig":
			signature = true
		}
	}
	return installer && manifest && signature
}

func (d *downloadState) run(ctx context.Context, src packageSource, current, version string, emit func()) {
	emit()
	last := int64(-1)
	err := src.fetch(ctx, current, version, func(n, total int64) {
		percent := 100 * n / total
		if percent == last {
			return
		}
		last = percent
		d.mu.Lock()
		d.progress.Phase = updateDownloading
		d.progress.Bytes = n
		d.progress.Total = total
		d.mu.Unlock()
		emit()
	})
	if err == nil {
		src.cleanupOlder(version)
	}
	d.finish(ctx, err)
	emit()
}
