package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"splitway/internal/selfupdate"
)

func TestVerifiedLaunch(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	version := "1.2.3"
	dir := filepath.Join(cache, version)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	exe := []byte("test installer")
	sum := sha256.Sum256(exe)
	data, err := json.Marshal(selfupdate.Manifest{Version: version, File: selfupdate.Installer, Size: int64(len(exe)), SHA256: hex.EncodeToString(sum[:])})
	if err != nil {
		t.Fatal(err)
	}
	put := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	sig := ed25519.Sign(priv, data)
	put("update.json", data)
	put("update.json.sig", sig)
	put(selfupdate.Installer, exe)
	// The sandbox cannot open ancestors of t.TempDir. Production locks the
	// parent chain as well, covered separately by selfupdate's tests.
	lock := func(path string) (*selfupdate.LockedFile, error) {
		name, err := syscall.UTF16PtrFromString(path)
		if err != nil {
			return nil, err
		}
		h, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0, 0)
		if err != nil {
			return nil, err
		}
		return &selfupdate.LockedFile{File: os.NewFile(uintptr(h), path)}, nil
	}
	calls := 0
	run := func(path string) int {
		calls++
		if path != filepath.Join(dir, selfupdate.Installer) {
			t.Fatalf("unexpected file %s", path)
		}
		if os.WriteFile(path, []byte("replace"), 0600) == nil {
			t.Fatal("installer writable at launch")
		}
		return 1602
	}
	if verifiedLaunch(cache, "1.2.2", version, pub, lock, run) != selfupdate.Cancelled || calls != 1 {
		t.Fatal("expected cancelled install")
	}
	if verifiedLaunch(cache, version, version, pub, lock, run) != selfupdate.Failed {
		t.Fatal("same version")
	}
	if verifiedLaunch(cache, "1.0.0", "../1.2.3", pub, lock, run) != selfupdate.Failed {
		t.Fatal("path accepted")
	}
	put("update.json.sig", append(sig, 'x'))
	if verifiedLaunch(cache, "1.0.0", version, pub, lock, run) != selfupdate.Failed {
		t.Fatal("bad signature")
	}
	put("update.json.sig", sig)
	put(selfupdate.Installer, []byte("fake installer"))
	if verifiedLaunch(cache, "1.0.0", version, pub, lock, run) != selfupdate.Failed || calls != 1 {
		t.Fatal("ran modified installer")
	}
}

func TestBurnResult(t *testing.T) {
	for code, want := range map[int]int{0: selfupdate.Success, 1223: selfupdate.Cancelled, 1602: selfupdate.Cancelled, 0x800704c7: selfupdate.Cancelled, 0x80070642: selfupdate.Cancelled, 3010: selfupdate.Reboot, 1641: selfupdate.Reboot, 1603: selfupdate.Failed, -1: selfupdate.Failed} {
		if got := burnResult(code); got != want {
			t.Errorf("%d: got %d want %d", code, got, want)
		}
	}
}
