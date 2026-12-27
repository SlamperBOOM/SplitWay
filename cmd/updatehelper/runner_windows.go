package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"

	"splitway/internal/selfupdate"
)

func burnResult(code int) int {
	switch code {
	case 0:
		return selfupdate.Success
	case 1223, 1602, 0x800704c7, 0x80070642:
		return selfupdate.Cancelled
	case 3010, 1641:
		return selfupdate.Reboot
	default:
		return selfupdate.Failed
	}
}

func readMetadata(dir *os.Root, name string, max int64) []byte {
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

func verifiedLaunch(cache, current, version string, key ed25519.PublicKey, lock func(string) (*selfupdate.LockedFile, error), run func(string) int) int {
	if !selfupdate.Newer(version, current) {
		return selfupdate.Failed
	}
	root := filepath.Join(cache, version)
	dir, err := os.OpenRoot(root)
	if err != nil {
		selfupdate.Failure("helper_cache", err)
		return selfupdate.Failed
	}
	defer dir.Close()
	data := readMetadata(dir, "update.json", selfupdate.MaxManifest)
	sig := readMetadata(dir, "update.json.sig", ed25519.SignatureSize)
	m, err := selfupdate.Verify(key, data, sig, version)
	if err != nil {
		selfupdate.Failure("helper_manifest", err)
		return selfupdate.Failed
	}

	// Keep both the image and the path to it locked while Burn runs.
	path := filepath.Join(root, selfupdate.Installer)
	f, err := lock(path)
	if err != nil {
		selfupdate.Failure("helper_lock", err)
		return selfupdate.Failed
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, m.Size+1))
	if err != nil || n != m.Size || hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		selfupdate.Trace("helper installer verification failed", "bytes", n, "expected", m.Size)
		return selfupdate.Failed
	}
	return burnResult(run(path))
}
