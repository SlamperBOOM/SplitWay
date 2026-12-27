package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"testing"

	"splitway/internal/selfupdate"
)

func TestSignLinuxRelease(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	const version = "1.2.3"
	const tag = "v" + version
	raw := []byte("synthetic package")
	file := selfupdate.DebianFile(version)
	if err = os.WriteFile(filepath.Join(dir, file), raw, 0600); err != nil {
		t.Fatal(err)
	}
	seed := base64.StdEncoding.EncodeToString(priv.Seed())
	if signPackage(dir, tag, "linux-arm64", seed, pub) == nil || signPackage(dir, tag, "windows-amd64", seed, pub) == nil {
		t.Fatal("wrong platform")
	}
	if err = signPackage(dir, tag, "linux-amd64", seed, pub); err != nil {
		t.Fatal(err)
	}
	doc, err := os.ReadFile(filepath.Join(dir, selfupdate.DebianManifest))
	if err != nil {
		t.Fatal(err)
	}
	sig, err := os.ReadFile(filepath.Join(dir, selfupdate.DebianManifest+".sig"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := selfupdate.VerifyDebian(pub, doc, sig, version)
	if err != nil || m.File != file || m.Size != int64(len(raw)) {
		t.Fatal("invalid Linux manifest")
	}
	if _, err = selfupdate.Verify(pub, doc, sig, version); err == nil {
		t.Fatal("Linux metadata accepted for Windows")
	}
	if _, err = os.Stat(filepath.Join(dir, "update.json")); !os.IsNotExist(err) {
		t.Fatal("unexpected Windows metadata")
	}
}

func TestSignRelease(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	data := []byte("final package")
	if err := os.WriteFile(filepath.Join(dir, selfupdate.Installer), data, 0600); err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString(priv.Seed())
	for _, invalid := range []struct {
		tag, seed string
		pin       ed25519.PublicKey
	}{
		{"v1.2.3", "", pub},
		{"v1.2.3", "invalid", pub},
		{"v1.2.3", key, nil},
		{"v1.2.3", key, make(ed25519.PublicKey, ed25519.PublicKeySize)},
		{"1.2.3", key, pub},
		{"v01.2.3", key, pub},
		{"v1.2.3-beta", key, pub},
	} {
		if signPackage(dir, invalid.tag, "windows-amd64", invalid.seed, invalid.pin) == nil {
			t.Fatal("signed invalid release")
		}
	}
	if err := signPackage(dir, "v1.2.3", "windows-amd64", key, pub); err != nil {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	doc, sig := read("update.json"), read("update.json.sig")
	m, err := selfupdate.Verify(pub, doc, sig, "1.2.3")
	if err != nil || m.Size != int64(len(data)) || m.File != "SplitwaySetup.exe" {
		t.Fatalf("signed metadata: %+v, %v", m, err)
	}
	// Exercise the client's size and SHA-256 checks on the final bundle.
	if err := selfupdate.CopyVerified(t.Context(), bytes.NewReader(data), io.Discard, m, nil); err != nil {
		t.Fatal(err)
	}
	for _, changed := range [][]byte{data[:len(data)-1], append(data, 0), []byte("other package")} {
		if selfupdate.CopyVerified(t.Context(), bytes.NewReader(changed), io.Discard, m, nil) == nil {
			t.Fatal("accepted a different installer after manifest signing")
		}
	}
	if _, err := selfupdate.Verify(pub, append(doc, ' '), sig, "1.2.3"); err == nil {
		t.Fatal("accepted reserialized manifest")
	}
}
