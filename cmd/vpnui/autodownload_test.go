package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"splitway/internal/selfupdate"
	"splitway/internal/store"
)

func backgroundOffer() *ReleaseOffer {
	return &ReleaseOffer{Version: testVersion, Downloadable: true}
}

func TestAutomaticDownloadConsent(t *testing.T) {
	on := store.Settings{UpdateCheck: "on", AutoDownload: true}
	for _, set := range []store.Settings{{}, {UpdateCheck: "on"}, {UpdateCheck: "off", AutoDownload: true}, {UpdateCheck: "on", AutoDownload: true, SkippedVersion: testVersion}} {
		r := releaseState{offer: backgroundOffer()}
		if _, _, ok := r.startAutomatic(t.Context(), set); ok {
			t.Fatalf("download without consent: %+v", set)
		}
	}
	r := releaseState{manual: backgroundOffer()}
	if _, _, ok := r.startAutomatic(t.Context(), on); ok {
		t.Fatal("manual check triggered download")
	}
	r.offer = backgroundOffer()
	r.offer.Downloadable = false
	if _, _, ok := r.startAutomatic(t.Context(), on); ok {
		t.Fatal("unsigned offer")
	}
	r.offer.Downloadable = true
	ctx, _, ok := r.startAutomatic(t.Context(), on)
	if !ok {
		t.Fatal("automatic download not started")
	}
	if _, err := r.beginDownload(t.Context(), testVersion); err == nil {
		t.Fatal("duplicate manual download")
	}
	r.download.stop(testVersion)
	if ctx.Err() != context.Canceled {
		t.Fatal("not cancelled")
	}
	r.download.finish(ctx, ctx.Err())
	if _, _, ok := r.startAutomatic(t.Context(), on); ok {
		t.Fatal("retried cancelled version")
	}
	manual, err := r.beginDownload(t.Context(), testVersion)
	if err != nil {
		t.Fatal(err)
	}
	r.download.stopAutomatic()
	if manual.Err() != nil {
		t.Fatal("preference change cancelled manual download")
	}
	r.download.shutdown()
	if manual.Err() != context.Canceled {
		t.Fatal("quit did not stop download")
	}
	r.download.finish(manual, manual.Err())
	if r.download.snapshot().Phase != updateCancelled {
		t.Fatal("unexpected install on quit")
	}
}

func TestAutomaticDownloadOnceAndRestart(t *testing.T) {
	set := store.Settings{UpdateCheck: "on", AutoDownload: true}
	src, _ := testSource(t, nil)
	count := atomic.Int32{}
	transport := src.transport
	src.transport = assetTransport(func(req *http.Request) (*http.Response, error) {
		count.Add(1)
		return transport.RoundTrip(req)
	})
	r := releaseState{offer: backgroundOffer()}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			ctx, version, ok := r.startAutomatic(t.Context(), set)
			if ok {
				r.download.run(ctx, src, "1.0.0", version, func() {})
			}
		})
	}
	wg.Wait()
	if count.Load() != 3 || r.download.snapshot().Phase != updateReady {
		t.Fatalf("requests=%d, progress=%+v", count.Load(), r.download.snapshot())
	}
	r.download.shutdown()
	if r.download.snapshot().Phase != updateReady {
		t.Fatal("quit changed ready package")
	}
	var restarted releaseState
	if !restarted.restoreDownload(t.Context(), src, "1.0.0", set) || restarted.offer.Version != testVersion || restarted.download.snapshot().Phase != updateReady {
		t.Fatal("lost ready package")
	}
	if _, _, ok := restarted.startAutomatic(t.Context(), set); ok || count.Load() != 3 {
		t.Fatal("restart repeated request")
	}
	skipped := set
	skipped.SkippedVersion = testVersion
	if new(releaseState).restoreDownload(t.Context(), src, "1.0.0", skipped) {
		t.Fatal("restored skipped version")
	}
	path := filepath.Join(src.cache, testVersion, selfupdate.Installer)
	if err := os.WriteFile(path, []byte("x"+testInstaller[1:]), 0600); err != nil {
		t.Fatal(err)
	}
	if new(releaseState).restoreDownload(t.Context(), src, "1.0.0", set) {
		t.Fatal("restored corrupted cache")
	}
}

func TestReplaceBackgroundRelease(t *testing.T) {
	set := store.Settings{UpdateCheck: "on", AutoDownload: true}
	r := releaseState{offer: backgroundOffer()}
	ctx, _, ok := r.startAutomatic(t.Context(), set)
	if !ok {
		t.Fatal("not started")
	}
	r.setOfferLocked(&ReleaseOffer{Version: "2.0.0", Downloadable: true})
	if ctx.Err() != context.Canceled {
		t.Fatal("superseded download continued")
	}
	r.download.finish(ctx, ctx.Err())
	next, version, ok := r.startAutomatic(t.Context(), set)
	if !ok || version != "2.0.0" {
		t.Fatal("new version not started")
	}
	r.download.stopAutomatic()
	if next.Err() != context.Canceled {
		t.Fatal("consent revoked")
	}
	r.download.finish(next, next.Err())
	src, _ := testSource(t, nil)
	old := filepath.Join(src.cache, "1.1.0")
	if err := os.Mkdir(old, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"keep.txt", selfupdate.Installer, selfupdate.Installer + ".part", "update.json", "update.json.sig"} {
		if err := os.WriteFile(filepath.Join(old, name), []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	src.cleanupOlder(testVersion)
	entries, err := os.ReadDir(old)
	if err != nil || len(entries) != 1 || entries[0].Name() != "keep.txt" {
		t.Fatalf("cleanup: %v, %v", entries, err)
	}
}
