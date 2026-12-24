// Command signrelease signs the exact manifest bytes for a final Windows or Linux package.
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
	target := flag.String("target", "windows-amd64", "release target: windows-amd64 or linux-amd64")
	flag.Parse()
	if err := signPackage(*dir, *tag, *target, os.Getenv("SPLITWAY_UPDATE_SEED"), selfupdate.PublicKey()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func signPackage(dir, tag, target, encoded string, pin ed25519.PublicKey) error {
	version, ok := strings.CutPrefix(tag, "v")
	if !ok || !selfupdate.Stable(version) {
		return errors.New("expected stable tag vX.Y.Z")
	}
	file, manifest, verify := selfupdate.Installer, "update.json", selfupdate.Verify
	switch target {
	case "windows-amd64":
	case "linux-amd64":
		file, manifest, verify = selfupdate.DebianFile(version), selfupdate.DebianManifest, selfupdate.VerifyDebian
	default:
		return errors.New("unknown release target")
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
	f, err := root.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, selfupdate.MaxSize+1))
	if err != nil {
		return err
	}
	m := selfupdate.Manifest{Version: version, File: file, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	sig := ed25519.Sign(key, data)
	if _, err := verify(pin, data, sig, version); err != nil {
		return err
	}
	if err := root.WriteFile(manifest, data, 0600); err != nil {
		return err
	}
	return root.WriteFile(manifest+".sig", sig, 0600)
}
