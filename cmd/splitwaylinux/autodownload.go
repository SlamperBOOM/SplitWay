//go:build (linux && !android) || darwin

package main

import (
	"context"
	"crypto/ed25519"
	"io"
	"os"
	"strings"

	"splitway/internal/selfupdate"
	"splitway/internal/store"
)

func autoEnabled(set store.Settings) bool {
	return set.UpdateCheck == "on" && set.AutoDownload
}

// A manual check never supplies the automatic offer. The two paths compete
// for the same transfer slot. A cancellation waits for an explicit retry.
func (r *releaseState) startAutomatic(ctx context.Context, set store.Settings) (context.Context, string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	offer := r.offer
	if !autoEnabled(set) || offer == nil || !offer.Downloadable || ctx.Err() != nil ||
		(selfupdate.Stable(set.SkippedVersion) && !selfupdate.Newer(offer.Version, set.SkippedVersion)) {
		return nil, "", false
	}
	d := &r.download
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.progress.Version == offer.Version {
		return nil, "", false
	}
	child, ok := d.beginLocked(ctx, offer.Version, true)
	return child, offer.Version, ok
}

// The caller holds r.mu. A superseded transfer must release the shared
// download slot before the next one starts.
func (r *releaseState) setOfferLocked(offer *ReleaseOffer) {
	r.offer = offer
	if r.restoreCancel != nil {
		r.restoreCancel()
	}
	r.recovered = true
	d := &r.download
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.background && d.cancel != nil && (offer == nil || !offer.Downloadable || offer.Version != d.progress.Version) {
		d.cancel()
	}
}

func (r *releaseState) disableAutoLocked() {
	if r.restoreCancel != nil {
		r.restoreCancel()
	}
	r.recovered = false
	r.download.stopAutomatic()
}

func (d *downloadState) stopAutomatic() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.background && d.cancel != nil {
		d.cancel()
	}
}

func (d *downloadState) shutdown() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	if d.cancel != nil {
		d.cancel()
	}
}

// Recover only an authenticated, complete package. This never contacts GitHub
// or changes the release-check clock, even after restarting offline.
func (r *releaseState) restoreDownload(ctx context.Context, src packageSource, current string, set store.Settings) bool {
	if !autoEnabled(set) || len(src.key) != ed25519.PublicKeySize {
		return false
	}
	r.mu.Lock()
	if r.recovered || r.offer != nil || r.download.snapshot().Phase != "" {
		r.mu.Unlock()
		return false
	}
	r.recovered = true
	ctx, cancel := context.WithCancel(ctx)
	r.restoreCancel = cancel
	r.mu.Unlock()
	defer cancel()
	base, _, _ := strings.Cut(current, "-")
	src.cleanupOlder(base)
	version := ""
	entries, _ := os.ReadDir(src.cache)
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() && linuxUpgrade(name, current) && (version == "" || selfupdate.Newer(name, version)) {
			version = name
		}
	}
	if version == "" || (selfupdate.Stable(set.SkippedVersion) && !selfupdate.Newer(version, set.SkippedVersion)) {
		return false
	}
	total, ok := src.restoreSize(ctx, version)
	if !ok {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	d := &r.download
	d.mu.Lock()
	defer d.mu.Unlock()
	if ctx.Err() != nil || d.closed || d.progress.Phase != "" || r.offer != nil || !r.recovered {
		return false
	}
	r.offer = offerForVersion(current, version)
	r.offer.Downloadable = true
	d.progress = UpdateProgress{Version: version, Phase: updateReady, Bytes: total, Total: total}
	d.background = true
	return true
}

func (s packageSource) restoreSize(ctx context.Context, version string) (int64, bool) {
	root, err := os.OpenRoot(s.cache)
	if err != nil {
		return 0, false
	}
	defer root.Close()
	dir, err := root.OpenRoot(version)
	if err != nil {
		return 0, false
	}
	defer dir.Close()
	read := func(name string, max int64) []byte {
		f, err := dir.Open(name)
		if err != nil {
			return nil
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, max+1))
		if err != nil || int64(len(data)) > max {
			return nil
		}
		return data
	}
	m, err := selfupdate.VerifyDebian(s.key, read(selfupdate.DebianManifest, selfupdate.MaxManifest), read(selfupdate.DebianManifest+".sig", ed25519.SignatureSize), version)
	return m.Size, err == nil && cachedPackage(ctx, dir, m)
}

// Delete only our own files in older version directories. A running helper
// or unrelated files may keep a directory alive until a later cleanup.
func (s packageSource) cleanupOlder(version string) {
	root, err := os.OpenRoot(s.cache)
	if err != nil {
		return
	}
	defer root.Close()
	entries, _ := os.ReadDir(s.cache)
	for _, e := range entries {
		if !e.IsDir() || !selfupdate.Newer(version, e.Name()) {
			continue
		}
		dir, err := root.OpenRoot(e.Name())
		if err != nil {
			continue
		}
		for _, name := range []string{selfupdate.DebianFile(e.Name()), selfupdate.DebianFile(e.Name()) + ".part", selfupdate.DebianManifest, selfupdate.DebianManifest + ".sig"} {
			_ = dir.Remove(name)
		}
		_ = dir.Close()
		_ = root.Remove(e.Name())
	}
}
