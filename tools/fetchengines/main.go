// Command fetchengines downloads every entry of engines/engines.lock into
// engines/bin/<name>/, verifies SHA-256, and extracts the pinned binaries from zip archives or
// from an MSI administrative extract. It fails on any mismatch and skips files already verified.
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
	"os/exec"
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
	if len(e.Binaries) > 0 {
		return unpack(file, dir, e, nil)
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

// unpack writes every pinned member of the downloaded artifact to dir under its base name and
// verifies it (contracts/engines-lock.md). admin runs an MSI administrative extract; nil means
// msiexec.
func unpack(artifact, dir string, e engine.LockEntry, admin func(msi, target string) error) error {
	switch e.Extract {
	case "zip":
		return unpackZip(artifact, dir, e.Binaries)
	case "msi":
		if admin == nil {
			admin = msiAdmin
		}
		return unpackMSI(artifact, dir, e.Binaries, admin)
	}
	return fmt.Errorf("extract must be \"zip\" or \"msi\" when binaries are set, got %q", e.Extract)
}

// zipMatch: a key with a folder must equal the member path; a bare base name (001 entries)
// matches that name in any folder.
func zipMatch(member, key string) bool {
	if strings.Contains(key, "/") {
		return member == key
	}
	return path.Base(member) == key
}

func unpackZip(archive, dir string, binaries map[string]string) error {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer zr.Close()
	for key, want := range binaries {
		dst := filepath.Join(dir, path.Base(key))
		if engine.HashFile(dst) == strings.ToLower(want) {
			continue
		}
		found := false
		for _, zf := range zr.File {
			if zf.FileInfo().IsDir() || !zipMatch(zf.Name, key) {
				continue
			}
			found = true
			if err := extractOne(zf, dst); err != nil {
				return err
			}
			break
		}
		if !found {
			return fmt.Errorf("%s not found in %s", key, filepath.Base(archive))
		}
		if got := engine.HashFile(dst); got != strings.ToLower(want) {
			_ = os.Remove(dst)
			return fmt.Errorf("%s: sha256 mismatch after extract: got %s, want %s", key, got, want)
		}
	}
	return nil
}

// unpackMSI runs an administrative extract into a temp folder and copies each pinned base name
// whose hash matches (an MSI may carry the same file name in several folders).
func unpackMSI(msi, dir string, binaries map[string]string, admin func(msi, target string) error) error {
	tmp, err := os.MkdirTemp("", "fetchengines-msi-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := admin(msi, tmp); err != nil {
		return fmt.Errorf("administrative extract of %s: %w", filepath.Base(msi), err)
	}
	found := map[string]bool{}
	err = filepath.WalkDir(tmp, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		for key, want := range binaries {
			if found[key] || !strings.EqualFold(d.Name(), path.Base(key)) || engine.HashFile(p) != strings.ToLower(want) {
				continue
			}
			if err := copyFile(p, filepath.Join(dir, path.Base(key))); err != nil {
				return err
			}
			found[key] = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	for key := range binaries {
		if !found[key] {
			return fmt.Errorf("%s with the pinned hash not found in %s", key, filepath.Base(msi))
		}
	}
	return nil
}

func msiAdmin(msi, target string) error {
	abs, err := filepath.Abs(msi)
	if err != nil {
		return err
	}
	// #nosec G204 -- msiexec with a hash-verified MSI from engines.lock and a temp target
	cmd := exec.Command("msiexec", "/a", abs, "/qn", "TARGETDIR="+target)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("msiexec: %w %s", err, out)
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src) // #nosec G304 -- inside our own temp extract
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst) // #nosec G304 -- base name only, from lock
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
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
