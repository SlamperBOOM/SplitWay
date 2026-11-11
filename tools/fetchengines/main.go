// Command fetchengines downloads every entry of engines/engines.lock into
// engines/bin/<name>/, verifies SHA-256, and extracts the pinned binaries from
// zip archives. It fails on any mismatch and skips files already verified.
package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"customvpnclient/internal/engine"
)

func main() {
	lockPath := flag.String("lock", "engines/engines.lock", "path to engines.lock")
	outDir := flag.String("out", "engines/bin", "output directory")
	flag.Parse()

	lock, err := engine.LoadLock(*lockPath)
	if err != nil {
		fail(err)
	}
	client := &http.Client{Timeout: 10 * time.Minute}
	for _, e := range lock.Engines {
		if err := fetch(client, e, filepath.Join(*outDir, e.Name)); err != nil {
			fail(fmt.Errorf("%s: %w", e.Name, err))
		}
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "fetchengines:", err)
	os.Exit(1)
}

func fetch(client *http.Client, e engine.LockEntry, dir string) error {
	if e.SHA256 == "" {
		return errors.New("sha256 missing in engines.lock; refusing to download an unpinned file")
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	file := filepath.Join(dir, path.Base(e.URL))
	if engine.HashFile(file) == strings.ToLower(e.SHA256) {
		fmt.Printf("%s %s: already verified\n", e.Name, e.Version)
	} else {
		fmt.Printf("%s %s: downloading %s\n", e.Name, e.Version, e.URL)
		if err := download(client, e.URL, file, e.SHA256); err != nil {
			return err
		}
	}
	if len(e.Binaries) > 0 && strings.HasSuffix(strings.ToLower(file), ".zip") {
		return extract(file, dir, e.Binaries)
	}
	return nil
}

func download(client *http.Client, url, dst, want string) error {
	resp, err := client.Get(url) // #nosec G107 -- URL comes from the reviewed engines.lock
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	tmp := dst + ".part"
	f, err := os.Create(tmp) // #nosec G304 -- path built from lock entry name
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != strings.ToLower(want) {
		_ = os.Remove(tmp)
		return fmt.Errorf("sha256 mismatch: got %s, want %s", got, want)
	}
	return os.Rename(tmp, dst)
}

// extract copies each pinned binary (matched by base name) out of the archive and verifies it.
func extract(archive, dir string, binaries map[string]string) error {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer zr.Close()
	found := map[string]bool{}
	for _, zf := range zr.File {
		name := path.Base(zf.Name)
		want, ok := binaries[name]
		if !ok || zf.FileInfo().IsDir() {
			continue
		}
		dst := filepath.Join(dir, name)
		if engine.HashFile(dst) != strings.ToLower(want) {
			if err := extractOne(zf, dst); err != nil {
				return err
			}
			if got := engine.HashFile(dst); got != strings.ToLower(want) {
				_ = os.Remove(dst)
				return fmt.Errorf("%s: sha256 mismatch after extract: got %s, want %s", name, got, want)
			}
		}
		found[name] = true
	}
	for name := range binaries {
		if !found[name] {
			return fmt.Errorf("%s not found in %s", name, filepath.Base(archive))
		}
	}
	return nil
}

func extractOne(zf *zip.File, dst string) error {
	rc, err := zf.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	f, err := os.Create(dst) // #nosec G304 -- base name only, from lock
	if err != nil {
		return err
	}
	_, err = io.Copy(f, io.LimitReader(rc, 512<<20)) // #nosec G110 -- bounded, hash-verified after
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
