package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"splitway/internal/selfupdate"
)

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
		if sign(dir, invalid.tag, invalid.seed, invalid.pin) == nil {
			t.Fatal("signed invalid release")
		}
	}
	if err := sign(dir, "v1.2.3", key, pub); err != nil {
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
	if _, err := selfupdate.Verify(pub, append(doc, ' '), sig, "1.2.3"); err == nil {
		t.Fatal("accepted reserialized manifest")
	}
}
