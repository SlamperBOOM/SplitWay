package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"customvpnclient/internal/engine"
)

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func makeZip(t *testing.T, files map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "a.zip")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	return p
}

func TestUnpackZip(t *testing.T) {
	z := makeZip(t, map[string]string{
		"win10/ovpn-dco.inf":     "old",
		"win11/ovpn-dco.inf":     "new",
		"pkg-1.0/sing-box.exe":   "sb",
		"wintun/bin/arm/x.dll":   "arm",
		"wintun/bin/amd64/x.dll": "amd",
	})
	out := t.TempDir()
	e := engine.LockEntry{Name: "d", Extract: "zip", Binaries: map[string]string{
		"win11/ovpn-dco.inf":     sum("new"),
		"sing-box.exe":           sum("sb"), // bare base name matches any folder (001 entries)
		"wintun/bin/amd64/x.dll": sum("amd"),
	}}
	if err := unpack(z, out, e, nil); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"ovpn-dco.inf": "new", "sing-box.exe": "sb", "x.dll": "amd"} {
		if b, _ := os.ReadFile(filepath.Join(out, name)); string(b) != body {
			t.Errorf("%s = %q, want %q", name, b, body)
		}
	}

	e.Binaries["win11/missing.sys"] = sum("x")
	if err := unpack(z, t.TempDir(), e, nil); err == nil || !strings.Contains(err.Error(), "missing.sys") {
		t.Errorf("missing member: err = %v", err)
	}
	bad := engine.LockEntry{Name: "d", Extract: "zip", Binaries: map[string]string{"win11/ovpn-dco.inf": sum("other")}}
	if err := unpack(z, t.TempDir(), bad, nil); err == nil {
		t.Error("hash mismatch accepted")
	}
}

func TestUnpackMSI(t *testing.T) {
	admin := func(msi, target string) error {
		for p, body := range map[string]string{
			`OpenVPN\bin\openvpn.exe`:      "ovpn",
			`OpenVPN\bin\vcruntime140.dll`: "vc",
			`OpenVPN\alt\vcruntime140.dll`: "vc-alt",
		} {
			full := filepath.Join(target, p)
			if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
				return err
			}
			if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
				return err
			}
		}
		return nil
	}
	out := t.TempDir()
	e := engine.LockEntry{Name: "openvpn", Extract: "msi", Binaries: map[string]string{
		"openvpn.exe": sum("ovpn"), "vcruntime140.dll": sum("vc"),
	}}
	if err := unpack("x.msi", out, e, admin); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "vcruntime140.dll")); string(b) != "vc" {
		t.Errorf("picked the wrong duplicate: %q", b)
	}
	e.Binaries["tapctl.exe"] = sum("t")
	if err := unpack("x.msi", t.TempDir(), e, admin); err == nil || !strings.Contains(err.Error(), "tapctl.exe") {
		t.Errorf("missing member: err = %v", err)
	}
}

func TestUnpackNeedsExtract(t *testing.T) {
	e := engine.LockEntry{Name: "x", Binaries: map[string]string{"a.exe": sum("a")}}
	if err := unpack("a.zip", t.TempDir(), e, nil); err == nil {
		t.Error("binaries without extract accepted")
	}
}
