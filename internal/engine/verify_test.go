package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func TestVerifyBinary(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "sing-box.exe")
	hash := writeFile(t, bin, "pinned binary")
	direct := filepath.Join(dir, "tool.exe")
	directHash := writeFile(t, direct, "direct download")

	lock := Lock{Engines: []LockEntry{
		{Name: "sing-box", URL: "https://example/sing-box.zip", SHA256: "aa", Binaries: map[string]string{"sing-box.exe": hash}},
		{Name: "tool", URL: "https://example/tool.exe", SHA256: directHash},
	}}

	if err := lock.VerifyBinary(bin); err != nil {
		t.Fatalf("pinned binary rejected: %v", err)
	}
	if err := lock.VerifyBinary(direct); err != nil {
		t.Fatalf("direct binary rejected: %v", err)
	}

	writeFile(t, bin, "tampered")
	if err := lock.VerifyBinary(bin); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("tampered binary: got %v, want ErrIntegrity", err)
	}

	other := filepath.Join(dir, "unknown.exe")
	writeFile(t, other, "x")
	if err := lock.VerifyBinary(other); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("unknown binary: got %v, want ErrIntegrity", err)
	}

	if err := lock.VerifyBinary(filepath.Join(dir, "missing.exe")); err == nil {
		t.Fatal("missing binary accepted")
	}
}

func TestLoadLock(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "engines.lock")
	writeFile(t, p, `{"engines":[{"name":"a","version":"1","url":"u","sha256":"ab","license":"MIT"}]}`)
	l, err := LoadLock(p)
	if err != nil || len(l.Engines) != 1 || l.Engines[0].Name != "a" {
		t.Fatalf("LoadLock = %+v, %v", l, err)
	}
	writeFile(t, p, `{"engines":[{"name":"a","bogus":1}]}`)
	if _, err := LoadLock(p); err == nil {
		t.Fatal("unknown field accepted")
	}
}

func TestLoadLockV2(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "engines.lock")
	cases := []struct {
		name, body string
		ok         bool
	}{
		{"zip with paths", `{"engines":[{"name":"d","version":"1","url":"u","sha256":"ab","license":"MIT","extract":"zip","binaries":{"win11/ovpn-dco.inf":"cd"}}]}`, true},
		{"msi with source", `{"engines":[{"name":"o","version":"1","url":"u","sha256":"ab","license":"GPL-2.0","extract":"msi","binaries":{"openvpn.exe":"cd"},"source":[{"url":"s","sha256":"ef"}]}]}`, true},
		{"binaries without extract", `{"engines":[{"name":"o","version":"1","url":"u","sha256":"ab","license":"MIT","binaries":{"a.exe":"cd"}}]}`, false},
		{"unknown extract", `{"engines":[{"name":"o","version":"1","url":"u","sha256":"ab","license":"MIT","extract":"rar","binaries":{"a.exe":"cd"}}]}`, false},
		{"duplicate base names", `{"engines":[{"name":"o","version":"1","url":"u","sha256":"ab","license":"MIT","extract":"zip","binaries":{"x/a.dll":"cd","y/a.dll":"ef"}}]}`, false},
		{"duplicate across entries", `{"engines":[{"name":"o","version":"1","url":"u","sha256":"ab","license":"MIT","extract":"zip","binaries":{"a.dll":"cd"}},{"name":"p","version":"1","url":"v","sha256":"ab","license":"MIT","extract":"zip","binaries":{"z/A.dll":"ef"}}]}`, false},
	}
	for _, c := range cases {
		writeFile(t, p, c.body)
		l, err := LoadLock(p)
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok=%v", c.name, err, c.ok)
		}
		if c.ok && c.name == "msi with source" && (len(l.Engines[0].Source) != 1 || l.Engines[0].Source[0].SHA256 != "ef" || l.Engines[0].Extract != "msi") {
			t.Errorf("%s: decoded %+v", c.name, l.Engines[0])
		}
	}
}

func TestVerifyBinaryByBaseName(t *testing.T) {
	dir := t.TempDir()
	inf := filepath.Join(dir, "ovpn-dco.inf")
	hash := writeFile(t, inf, "driver inf")
	lock := Lock{Engines: []LockEntry{{Name: "ovpn-dco", Extract: "zip", Binaries: map[string]string{"win11/ovpn-dco.inf": hash}}}}
	if err := lock.VerifyBinary(inf); err != nil {
		t.Fatalf("archive path key not matched by base name: %v", err)
	}
}
