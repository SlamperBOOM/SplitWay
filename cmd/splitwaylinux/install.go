//go:build (linux && !android) || darwin

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
	"splitway/internal/selfupdate"
)

var errInstallCancelled = errors.New("installation cancelled")

func (v *VPN) installRelease(version string) error {
	if !linuxUpgrade(version, clientVersion) || v.desktop.install == nil || v.desktop.active == nil || !v.desktop.active() {
		return errors.New("update requires an active window")
	}
	v.mu.Lock()
	if v.installing || v.stop != nil {
		v.mu.Unlock()
		return errBusy
	}
	d := &v.release.download
	d.mu.Lock()
	if d.closed || d.progress.Version != version || d.progress.Phase != updateReady || d.cancel != nil {
		d.mu.Unlock()
		v.mu.Unlock()
		return errors.New("update not ready for installation")
	}
	v.installing = true
	d.progress.Phase = updateInstalling
	d.mu.Unlock()
	v.mu.Unlock()
	v.emitUpdateProgress()
	go func() {
		phase := "installFailed"
		src, err := releasePackages()
		if err == nil {
			ctx, cancel := context.WithTimeout(v.context(), 15*time.Minute)
			defer cancel()
			err = src.install(ctx, version, v.desktop.install)
			if err == nil {
				phase = "installed"
			} else if errors.Is(err, errInstallCancelled) {
				phase = "installCancelled"
			}
		}
		v.mu.Lock()
		d.mu.Lock()
		d.progress.Phase = phase
		d.mu.Unlock()
		v.installing = false
		v.mu.Unlock()
		v.emitUpdateProgress()
	}()
	return nil
}

// The helper receives a length-delimited manifest, signature and package over
// a local socket. No user-controlled path, URL or option is opened by a root process.
func (s packageSource) install(ctx context.Context, version string, send func(context.Context, io.Reader) error) error {
	versionLength := len(version)
	if versionLength > 48 || !selfupdate.Stable(version) {
		return errors.New("invalid version")
	}
	dir := filepath.Join(s.cache, version)
	data, err := readSelection(filepath.Join(dir, selfupdate.DebianManifest), selfupdate.MaxManifest)
	if err != nil {
		return err
	}
	sig, err := readSelection(filepath.Join(dir, selfupdate.DebianManifest+".sig"), ed25519.SignatureSize)
	if err != nil {
		return err
	}
	m, err := selfupdate.VerifyDebian(s.key, data, sig, version)
	if err != nil {
		return err
	}
	cache, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer cache.Close()
	f, err := cache.OpenFile(m.File, os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if info, e := f.Stat(); e != nil || !info.Mode().IsRegular() {
		return errors.New("invalid Linux update")
	}
	if err = selfupdate.CopyVerified(ctx, f, io.Discard, m, nil); err != nil {
		return err
	}
	if _, err = f.Seek(0, 0); err != nil {
		return err
	}
	length := len(data)
	if length > selfupdate.MaxManifest {
		return errors.New("invalid Linux manifest size")
	}
	header := append([]byte{byte(versionLength)}, version...)
	header = binary.BigEndian.AppendUint32(header, uint32(length))
	return send(ctx, io.MultiReader(bytes.NewReader(header), bytes.NewReader(data), bytes.NewReader(sig), io.LimitReader(f, m.Size+1)))
}
