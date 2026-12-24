//go:build (linux && !android) || darwin

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"splitway/internal/ipc"
	"splitway/internal/selfupdate"
	"splitway/internal/store"
)

type testAssets map[string][]byte

func (a testAssets) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || (req.URL.Host != "github.com" && req.URL.Host != "api.github.com") {
		return nil, fmt.Errorf("non-release source")
	}
	body, ok := a[path.Base(req.URL.Path)]
	code := http.StatusOK
	if !ok {
		code = http.StatusNotFound
	}
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(body)), Request: req}, nil
}

func TestDesktopSignedLinuxRelease(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if offerForVersion("1.2.3-linux-beta1", "1.2.3") == nil || offerForVersion("1.2.3-linux-beta1", "1.2.2") != nil || offerForVersion("1.2.3", "1.2.3") != nil || offerForVersion("1.2.3-linux-beta1", "1.2.4-beta2") != nil {
		t.Fatal("wrong stable upgrade boundary")
	}
	const version = "99.1.3"
	file := selfupdate.DebianFile(version)
	manifest := selfupdate.DebianManifest
	pkg := []byte("synthetic QA package, never installed")
	info := selfupdate.Manifest{File: file, Size: int64(len(pkg)), SHA256: fmt.Sprintf("%x", sha256.Sum256(pkg)), Version: version}
	data, _ := json.Marshal(info)
	sig := ed25519.Sign(key, data)
	assets := testAssets{file: pkg, manifest: data, manifest + ".sig": sig}
	repo := newUpdateSource(releaseEndpoint, presetEndpoint)
	repo.client.Transport = assets
	rel := func(name string) []byte {
		return []byte(fmt.Sprintf(`{"tag_name":"v%s","html_url":"%sv%s","draft":false,"prerelease":false,"assets":[{"name":"%s","state":"uploaded"},{"name":"%s","state":"uploaded"},{"name":"%s.sig","state":"uploaded"}]}`, version, releasePage, version, name, manifest, manifest))
	}
	assets["latest"] = rel(selfupdate.Installer)
	if got, err := repo.latestRelease(t.Context(), clientVersion, ""); got != nil || err != nil {
		t.Fatal("Windows installer offered to Linux")
	}
	assets["latest"] = rel(file)
	ctx := t.Context()
	v := testDesktop(t)
	if v.Release() != nil || v.UpdateAction(version, "download") == nil {
		t.Fatal("unoffered version")
	}
	now := time.Now()
	if releaseDue(store.Settings{}, now) || !releaseDue(store.Settings{UpdateCheck: "on"}, now) {
		t.Fatal("release opt-in")
	}
	choice := "on"
	if _, err := v.SetSettings(ipc.SettingsParams{UpdateCheck: &choice}); err != nil {
		t.Fatal(err)
	}
	observe := func(s store.Settings) (store.Settings, error) {
		return v.SetSettings(ipc.SettingsParams{LastUpdateCheck: &s.LastUpdateCheck, LastUpdateSuccess: &s.LastUpdateSuccess})
	}
	if !v.release.check(ctx, repo, clientVersion, time.Now, v.GetSettings, observe) || v.Release() == nil || !v.Release().Downloadable {
		t.Fatal("verified release not offered")
	}
	if v.release.check(ctx, repo, clientVersion, time.Now, v.GetSettings, observe) {
		t.Fatal("ignored check interval")
	}
	var url string
	v.desktop.openURL = func(s string) error { url = s; return nil }
	if v.OpenRelease(version) != nil || url != releasePage+"v"+version || v.OpenRelease("../redirect") == nil {
		t.Fatal("release page validation")
	}
	src := packageSource{key: pub, cache: t.TempDir(), transport: assets}
	child, err := v.release.beginDownload(ctx, version)
	if err != nil {
		t.Fatal(err)
	}
	v.release.download.run(child, src, clientVersion, version, v.emitUpdateProgress)
	if p := v.UpdateProgress(); p.Phase != updateReady || p.Total != info.Size || p.Bytes != p.Total {
		t.Fatalf("download: %+v", p)
	}
	sent := false
	err = src.install(ctx, version, func(_ context.Context, in io.Reader) error {
		sent = true
		got, e := io.ReadAll(in)
		expected := append([]byte{byte(len(version))}, version...)
		if len(data) > selfupdate.MaxManifest {
			t.Fatal("manifest too large")
		}
		expected = binary.BigEndian.AppendUint32(expected, uint32(len(data)))
		expected = append(expected, data...)
		expected = append(expected, sig...)
		expected = append(expected, pkg...)
		if e != nil || !bytes.Equal(got, expected) {
			t.Fatal("mismatched installer payload")
		}
		return errInstallCancelled
	})
	if !sent || err != errInstallCancelled {
		t.Fatal("signed release transport")
	}
	if v.UpdateAction(version, "install") == nil {
		t.Fatal("installation without foreground confirmation")
	}
	if _, err := selfupdate.Verify(pub, data, sig, version); err == nil {
		t.Fatal("linux manifest accepted on Windows")
	}
	if _, err := selfupdate.VerifyDebian(selfupdate.PublicKey(), data, sig, version); err == nil {
		t.Fatal("laboratory key trusted in production")
	}
	settings := store.Settings{UpdateCheck: "on", AutoDownload: true}
	var restored releaseState
	if !restored.restoreDownload(ctx, src, clientVersion, settings) {
		t.Fatal("cannot restore authenticated package")
	}
	if err := os.WriteFile(filepath.Join(src.cache, version, file), bytes.Repeat([]byte{0}, len(pkg)), 0600); err != nil {
		t.Fatal(err)
	}
	restoredInvalid := new(releaseState)
	if restoredInvalid.restoreDownload(ctx, src, clientVersion, settings) {
		t.Fatal("tampered package restored")
	}
	for _, bad := range [][]byte{pkg[:len(pkg)-1], append(bytes.Clone(pkg), 1), []byte(strings.Repeat("x", len(pkg)))} {
		assets[file] = bad
		if src.fetch(ctx, clientVersion, version, func(int64, int64) {}) == nil {
			t.Fatal("accepted invalid payload")
		}
	}
	assets[file] = pkg
	assets[manifest+".sig"] = make([]byte, 64)
	if src.fetch(ctx, clientVersion, version, func(int64, int64) {}) == nil {
		t.Fatal("accepted unsigned metadata")
	}
	child, err = v.release.beginDownload(ctx, version)
	if err != nil || v.UpdateAction(version, "cancel") != nil || child.Err() != context.Canceled {
		t.Fatal("download cancellation")
	}
	v.release.download.finish(child, child.Err())
	if v.UpdateProgress().Phase != updateCancelled {
		t.Fatal("cancelled status")
	}
	if !v.release.activateVersion(version, clientVersion) || v.TakeReleaseActivation() == nil || v.TakeReleaseActivation() != nil {
		t.Fatal("single-use notification")
	}
	if v.DismissRelease(version, true) != nil || v.Release() != nil {
		t.Fatal("skip version")
	}
	prefs, _ := v.GetSettings()
	if prefs.SkippedVersion != version {
		t.Fatal("skipped version not persisted")
	}
}
