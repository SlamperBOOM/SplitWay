package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"splitway/internal/selfupdate"
)

// UpdateProgress is safe to send to the WebView. Paths, URLs and internal
// errors (which may include temporary credentials) stay out of the event.
type UpdateProgress struct {
	Reason  string `json:"reason,omitempty"`
	Version string `json:"version"`
	Phase   string `json:"phase"`
	Bytes   int64  `json:"bytes"`
	Total   int64  `json:"total"`
}

type downloadFailure string

func (e downloadFailure) Error() string { return string(e) }

func downloadReason(err error) string {
	var failure downloadFailure
	if errors.As(err, &failure) {
		return string(failure)
	}
	return "storage"
}

const (
	updateChecking    = "checking"
	updateDownloading = "downloading"
	updateReady       = "ready"
	updateInstalling  = "installing"
	updateFailed      = "failed"
	updateCancelled   = "cancelled"
)

func (p UpdateProgress) inProgressOrReady(version string) bool {
	if p.Version != version {
		return false
	}
	switch p.Phase {
	case updateChecking, updateDownloading, updateReady, updateInstalling, "installed", "reboot":
		return true
	}
	return false
}

type downloadState struct {
	mu             sync.Mutex
	progress       UpdateProgress
	cancel         context.CancelFunc
	pendingStartup bool
	background     bool
	closed         bool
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
	if d.closed || d.cancel != nil || d.progress.Phase == updateInstalling || d.progress.inProgressOrReady(version) {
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
		d.progress.Reason = downloadReason(err)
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
	redirectDenied := false
	client := http.Client{Transport: s.transport, Timeout: 10 * time.Minute, CheckRedirect: func(req *http.Request, prev []*http.Request) error {
		u := req.URL
		if len(prev) > 3 || u.Scheme != "https" || u.User != nil ||
			(u.Host != "release-assets.githubusercontent.com" && u.Host != "objects.githubusercontent.com") {
			redirectDenied = true
			return errors.New("untrusted redirect")
		}
		return nil
	}}
	res, err := client.Do(req)
	if err != nil {
		// An http.Client error can contain the signed redirect URL.
		if redirectDenied {
			return nil, downloadFailure("redirect")
		}
		reason := selfupdate.Failure(file, err)
		switch reason {
		case "dns", "tls", "timeout":
			return nil, downloadFailure(reason)
		}
		return nil, downloadFailure("network")
	}
	selfupdate.Trace("asset response", "file", file, "http_status", res.StatusCode)
	if res.StatusCode != http.StatusOK {
		_ = res.Body.Close()
		return nil, downloadFailure("http")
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
	if err != nil {
		selfupdate.Failure(file, err)
		return nil, downloadFailure("network")
	}
	if int64(len(data)) > limit {
		return nil, downloadFailure("metadata")
	}
	return data, nil
}

func (s packageSource) fetch(ctx context.Context, current, version string, progress func(int64, int64)) (failure error) {
	stage := "validate"
	defer func() {
		if failure == nil {
			selfupdate.Trace("package ready", "version", version)
			return
		}
		if ctx.Err() != nil {
			selfupdate.Trace("download cancelled", "stage", stage)
			return
		}
		reason := downloadReason(failure)
		if reason == "storage" {
			selfupdate.Failure(stage, failure)
		}
		selfupdate.Trace("download failed", "stage", stage, "reason", reason)
	}()
	current, _, _ = strings.Cut(current, "-")
	if !selfupdate.Newer(version, current) || len(s.key) != ed25519.PublicKeySize {
		return downloadFailure("metadata")
	}
	selfupdate.Trace("download started", "current", current, "version", version)
	stage = "manifest"
	data, err := s.metadata(ctx, version, "update.json", selfupdate.MaxManifest)
	if err != nil {
		return err
	}
	stage = "signature"
	sig, err := s.metadata(ctx, version, "update.json.sig", ed25519.SignatureSize)
	if err != nil {
		return err
	}
	stage = "verify_manifest"
	m, err := selfupdate.Verify(s.key, data, sig, version)
	if err != nil {
		if errors.Is(err, selfupdate.ErrSignature) {
			return downloadFailure("signature")
		}
		return downloadFailure("metadata")
	}
	selfupdate.Trace("manifest verified", "size", m.Size)
	stage = "cache"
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

	cached := cachedPackage(ctx, dir, m)
	selfupdate.Trace("cache checked", "verified", cached)
	if !cached {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := dir.Remove(selfupdate.Installer); err != nil && !os.IsNotExist(err) {
			return err
		}
		stage = "installer"
		if err := s.download(ctx, dir, m, progress); err != nil {
			return err
		}
	}
	// The helper must be able to authenticate the local file again even if
	// the network is unavailable at the time of the confirmed restart.
	stage = "save_metadata"
	for name, bytes := range map[string][]byte{"update.json": data, "update.json.sig": sig} {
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
	info, err := dir.Lstat(selfupdate.Installer)
	if err != nil || !info.Mode().IsRegular() || info.Size() != m.Size {
		return false
	}
	f, err := dir.Open(selfupdate.Installer)
	if err != nil {
		return false
	}
	defer f.Close()
	return checkPackage(ctx, f, io.Discard, m, nil) == nil
}

func (s packageSource) download(ctx context.Context, dir *os.Root, m selfupdate.Manifest, progress func(int64, int64)) error {
	body, err := s.open(ctx, m.Version, selfupdate.Installer)
	if err != nil {
		return err
	}
	defer body.Close()
	const part = selfupdate.Installer + ".part"
	// Clean up an interrupted transfer from a previous run.
	if err := dir.Remove(part); err != nil && !os.IsNotExist(err) {
		return err
	}
	f, err := dir.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	progress(0, m.Size)
	selfupdate.Trace("installer transfer started", "size", m.Size)
	err = checkPackage(ctx, body, f, m, progress)
	if err = errors.Join(err, f.Close(), ctx.Err()); err == nil {
		selfupdate.Trace("installer verified", "bytes", m.Size)
		err = dir.Rename(part, selfupdate.Installer)
		if err != nil {
			selfupdate.Failure("cache_rename", err)
		}
	}
	if err != nil {
		return errors.Join(err, dir.Remove(part))
	}
	return nil
}

func checkPackage(ctx context.Context, r io.Reader, dst io.Writer, m selfupdate.Manifest, progress func(int64, int64)) error {
	h := sha256.New()
	w := io.MultiWriter(dst, h)
	buf := make([]byte, 128<<10)
	var n int64
	for n < m.Size {
		if err := ctx.Err(); err != nil {
			return err
		}
		size := min(int64(len(buf)), m.Size-n)
		nn, err := io.ReadFull(r, buf[:size])
		if err != nil {
			selfupdate.Trace("transfer interrupted", "bytes", n+int64(nn), "expected", m.Size)
			selfupdate.Failure("installer_read", err)
			return downloadFailure("incomplete")
		}
		if _, err := w.Write(buf[:nn]); err != nil {
			return err
		}
		n += int64(nn)
		if progress != nil {
			progress(n, m.Size)
		}
	}
	if _, err := io.ReadFull(r, buf[:1]); err != io.EOF {
		if err != nil {
			selfupdate.Failure("installer_read", err)
			return downloadFailure("incomplete")
		}
		return downloadFailure("size")
	}
	if hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		return downloadFailure("checksum")
	}
	return ctx.Err()
}

func releasePackages() (packageSource, error) {
	cache, err := selfupdate.CacheDir()
	if err != nil {
		selfupdate.Failure("cache_dir", err)
		return packageSource{}, err
	}
	return packageSource{key: selfupdate.PublicKey(), cache: cache}, nil
}

type releaseAsset struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

func hasUpdateAssets(assets []releaseAsset, key ed25519.PublicKey) bool {
	if len(key) != ed25519.PublicKeySize {
		return false
	}
	var installer, manifest, signature bool
	for _, asset := range assets {
		if asset.State != "uploaded" {
			continue
		}
		switch asset.Name {
		case selfupdate.Installer:
			installer = true
		case "update.json":
			manifest = true
		case "update.json.sig":
			signature = true
		}
	}
	return installer && manifest && signature
}

func (d *downloadState) run(ctx context.Context, src packageSource, current, version string, emit func()) {
	d.mu.Lock()
	background := d.background
	d.mu.Unlock()
	selfupdate.Trace("download requested", "background", background)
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
