package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type assetTransport func(*http.Request) (*http.Response, error)

func (f assetTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

const testInstaller = "test installer bytes"
const testVersion = "1.10.0"

func testSource(t *testing.T, change func(map[string]any)) (packageSource, map[string]string) {
	t.Helper()
	h := sha256.Sum256([]byte(testInstaller))
	doc := map[string]any{
		"version": testVersion, "size": len(testInstaller), "file": "SplitwaySetup.exe", "sha256": hex.EncodeToString(h[:]),
	}
	if change != nil {
		change(doc)
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"update.json": string(data), "update.json.sig": string(ed25519.Sign(priv, data)),
		"SplitwaySetup.exe": testInstaller,
	}
	return packageSource{key: pub, cache: t.TempDir(), transport: assetTransport(func(req *http.Request) (*http.Response, error) {
		name, ok := strings.CutPrefix(req.URL.String(), "https://github.com/SlamperBOOM/SplitWay/releases/download/v"+testVersion+"/")
		body, exists := files[name]
		if !ok || !exists {
			return nil, errors.New("unexpected request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), ContentLength: -1}, nil
	})}, files
}

func TestRejectBadUpdate(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
		tamper func(map[string]string)
	}{
		{"wrong version", func(m map[string]any) { m["version"] = "1.9.9" }, nil},
		{"wrong file", func(m map[string]any) { m["file"] = "../other.exe" }, nil},
		{"wrong digest", func(m map[string]any) { m["sha256"] = strings.Repeat("a", 64) }, nil},
		{"wrong size", func(m map[string]any) { m["size"] = len(testInstaller) - 1 }, nil},
		{"oversized", func(m map[string]any) { m["size"] = 1 << 30 }, nil},
		{"empty", func(m map[string]any) { m["size"] = 0 }, nil},
		{"bad signature", nil, func(f map[string]string) { f["update.json.sig"] = strings.Repeat("a", 64) }},
		{"modified bytes", nil, func(f map[string]string) { f["update.json"] += "\n" }},
		{"missing signature", nil, func(f map[string]string) { delete(f, "update.json.sig") }},
		{"truncated stream", nil, func(f map[string]string) { f["SplitwaySetup.exe"] = "partial" }},
		{"modified installer", nil, func(f map[string]string) { f["SplitwaySetup.exe"] = "x" + testInstaller[1:] }},
		{"extra byte", nil, func(f map[string]string) { f["SplitwaySetup.exe"] += "x" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, files := testSource(t, tc.change)
			if tc.tamper != nil {
				tc.tamper(files)
			}
			if err := src.fetch(t.Context(), "1.9.0", testVersion, func(int64, int64) {}); err == nil {
				t.Fatal("accepted invalid update")
			}
			assertEmptyCache(t, src.cache)
		})
	}
}

func assertEmptyCache(t *testing.T, root string) {
	t.Helper()
	if err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			t.Errorf("left file %s", path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAssetRedirect(t *testing.T) {
	for _, url := range []string{
		"http://release-assets.githubusercontent.com/file",
		"https://release-assets.githubusercontent.com.example.org/file",
		"https://objects.githubusercontent.com:443/file",
		"https://user@release-assets.githubusercontent.com/file",
		"https://github.com/other/project",
	} {
		t.Run(url, func(t *testing.T) {
			src, _ := testSource(t, nil)
			calls := 0
			src.transport = assetTransport(func(*http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: 302, Header: http.Header{"Location": {url + "?token=SECRET"}}, Body: http.NoBody}, nil
			})
			err := src.fetch(t.Context(), "1.0.0", testVersion, func(int64, int64) {})
			if err == nil || calls != 1 || strings.Contains(err.Error(), "SECRET") {
				t.Fatalf("redirect: calls=%d, error=%v", calls, err)
			}
		})
	}
}

func TestDownloadAndRecheckCache(t *testing.T) {
	src, files := testSource(t, nil)
	var got, size int64
	fetch := func(current string) error {
		return src.fetch(t.Context(), current, testVersion, func(n, total int64) { got, size = n, total })
	}
	for _, current := range []string{testVersion, "2.0.0", "invalid"} {
		if fetch(current) == nil {
			t.Fatal("accepted non-upgrade")
		}
	}
	if err := fetch("1.9.0"); err != nil || got != int64(len(testInstaller)) || got != size {
		t.Fatalf("download: %v, progress %d/%d", err, got, size)
	}
	path := filepath.Join(src.cache, testVersion, "SplitwaySetup.exe")
	data, err := os.ReadFile(path)
	if err != nil || string(data) != testInstaller {
		t.Fatalf("installer %q: %v", data, err)
	}
	delete(files, "SplitwaySetup.exe")
	if err := fetch("1.9.0"); err != nil {
		t.Fatalf("did not reuse verified installer: %v", err)
	}
	if err := os.WriteFile(path, []byte("x"+testInstaller[1:]), 0600); err != nil {
		t.Fatal(err)
	}
	if fetch("1.9.0") == nil {
		t.Fatal("trusted corrupted cache")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("left bad installer in cache")
	}
}

func TestCancelDownload(t *testing.T) {
	var d downloadState
	ctx, ok := d.begin(t.Context(), testVersion)
	if !ok {
		t.Fatal("first download refused")
	}
	if _, ok := d.begin(t.Context(), testVersion); ok {
		t.Fatal("parallel download")
	}
	d.stop("9.0.0")
	if ctx.Err() != nil {
		t.Fatal("cancelled wrong version")
	}
	src, _ := testSource(t, nil)
	err := src.fetch(ctx, "1.0.0", testVersion, func(n, _ int64) {
		if n > 0 {
			d.stop(testVersion)
		}
	})
	d.finish(ctx, err)
	if err == nil || d.snapshot().Phase != updateCancelled {
		t.Fatalf("cancellation: %+v, %v", d.snapshot(), err)
	}
	assertEmptyCache(t, src.cache)
	ctx, ok = d.begin(t.Context(), testVersion)
	if !ok {
		t.Fatal("cannot retry")
	}
	d.finish(ctx, errors.New("test error"))
	if d.snapshot().Phase != updateFailed {
		t.Fatal("failed download marked ready")
	}
}

func TestReleaseAssets(t *testing.T) {
	src, _ := testSource(t, nil)
	assets := []releaseAsset{
		{Name: "SplitwaySetup.exe", State: "uploaded"},
		{Name: "update.json", State: "uploaded"},
		{Name: "update.json.sig", State: "uploaded"},
	}
	if !hasUpdateAssets(assets, src.key) {
		t.Fatal("missing valid offer")
	}
	if hasUpdateAssets(assets, nil) {
		t.Fatal("allowed download without trusted key")
	}
	if hasUpdateAssets(assets[:2], src.key) {
		t.Fatal("allowed unsigned release")
	}
	assets[2].State = "starter"
	if hasUpdateAssets(assets, src.key) {
		t.Fatal("offered incomplete upload")
	}
}

func TestDownloadProgress(t *testing.T) {
	src, _ := testSource(t, nil)
	var state downloadState
	ctx, ok := state.begin(t.Context(), testVersion)
	if !ok {
		t.Fatal("could not start download")
	}
	var phases []string
	state.run(ctx, src, "1.0.0", testVersion, func() {
		p := state.snapshot()
		if p.Version != testVersion || p.Bytes > p.Total {
			t.Fatalf("progress %+v", p)
		}
		phases = append(phases, p.Phase)
	})
	if len(phases) < 3 || phases[0] != updateChecking || phases[1] != updateDownloading || phases[len(phases)-1] != updateReady {
		t.Fatalf("unexpected phases %v", phases)
	}
}

func TestDownloadFailureReasons(t *testing.T) {
	for _, reason := range []string{"http", "signature", "incomplete", "checksum", "storage", "redirect"} {
		t.Run(reason, func(t *testing.T) {
			src, files := testSource(t, nil)
			switch reason {
			case "http":
				src.transport = assetTransport(func(*http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: 403, Body: http.NoBody}, nil
				})
			case "redirect":
				src.transport = assetTransport(func(*http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://example.invalid/?sig=private"}}, Body: http.NoBody}, nil
				})
			case "signature":
				files["update.json.sig"] = "invalid"
			case "incomplete":
				files["SplitwaySetup.exe"] = "short"
			case "checksum":
				files["SplitwaySetup.exe"] = strings.Repeat("x", len(testInstaller))
			case "storage":
				if err := os.WriteFile(filepath.Join(src.cache, testVersion), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			var d downloadState
			ctx, _ := d.begin(t.Context(), testVersion)
			d.run(ctx, src, "1.0.0", testVersion, func() {})
			if got := d.snapshot(); got.Phase != updateFailed || got.Reason != reason {
				t.Fatalf("unexpected progress %+v", got)
			}
		})
	}
}
