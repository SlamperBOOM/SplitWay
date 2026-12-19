// Command signrelease signs the exact manifest bytes for a final Burn bundle.
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"splitway/internal/selfupdate"
)

func main() {
	tag := flag.String("tag", "", "stable tag vX.Y.Z")
	dir := flag.String("dir", "dist", "directory containing the final installer")
	flag.Parse()
	if err := sign(*dir, *tag, os.Getenv("SPLITWAY_UPDATE_SEED"), selfupdate.PublicKey()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func sign(dir, tag, encoded string, pin ed25519.PublicKey) error {
	version, ok := strings.CutPrefix(tag, "v")
	if !ok || !selfupdate.Stable(version) {
		return errors.New("expected stable tag vX.Y.Z")
	}
	seed, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(seed) != ed25519.SeedSize {
		return errors.New("missing or invalid SPLITWAY_UPDATE_SEED")
	}
	key := ed25519.NewKeyFromSeed(seed)
	if !pin.Equal(key.Public()) {
		return errors.New("release key does not match pinned public key")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := root.Open(selfupdate.Installer)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, selfupdate.MaxSize+1))
	if err != nil {
		return err
	}
	m := selfupdate.Manifest{Version: version, File: selfupdate.Installer, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	sig := ed25519.Sign(key, data)
	if _, err := selfupdate.Verify(pin, data, sig, version); err != nil {
		return err
	}
	if err := root.WriteFile("update.json", data, 0600); err != nil {
		return err
	}
	return root.WriteFile("update.json.sig", sig, 0600)
}
