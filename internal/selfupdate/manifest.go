// Package selfupdate defines the release contract shared by the signer and client.
package selfupdate

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
)

var ErrSignature = errors.New("invalid release signature")

const (
	Installer   = "SplitwaySetup.exe"
	MaxSize     = 512 << 20
	MaxManifest = 4096

	// Ed25519 public key for signed update manifests. Existing clients
	// need a transition release signed by this key before rotation.
	publicKeyBase64 = "rlpiaOvRoOfoMe2Y484BUHGgNHbVEIzY6rjxLiQkc7s="
)

func PublicKey() ed25519.PublicKey {
	key, err := base64.StdEncoding.Strict().DecodeString(publicKeyBase64)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil
	}
	return key
}

var (
	stable = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	digest = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

func Stable(version string) bool { return stable.MatchString(version) }

func Newer(version, current string) bool {
	return Stable(version) && Stable(current) && slices.CompareFunc(strings.Split(version, "."), strings.Split(current, "."), func(x, y string) int {
		if len(x) != len(y) {
			return len(x) - len(y)
		}
		return strings.Compare(x, y)
	}) > 0
}

type Manifest struct {
	Version string `json:"version"`
	File    string `json:"file"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
}

func Verify(key ed25519.PublicKey, data, signature []byte, expected string) (Manifest, error) {
	return verify(key, data, signature, expected, Installer)
}

// DebianFile covers the target platform with the existing release signature.
// A valid Windows manifest must never authorize installation of a Debian file.
func DebianFile(version string) string { return "splitway_" + version + "_amd64.deb" }

const LinuxSocket = "/run/splitway-update.sock"
const DebianManifest = "update-linux-amd64.json"

func VerifyDebian(key ed25519.PublicKey, data, signature []byte, expected string) (Manifest, error) {
	return verify(key, data, signature, expected, DebianFile(expected))
}

func verify(key ed25519.PublicKey, data, signature []byte, expected, file string) (Manifest, error) {
	if len(key) != ed25519.PublicKeySize || len(data) > MaxManifest || !ed25519.Verify(key, data, signature) {
		return Manifest{}, ErrSignature
	}
	var m Manifest
	if json.Unmarshal(data, &m) != nil || !Stable(expected) || m.Version != expected ||
		m.File != file || m.Size <= 0 || m.Size > MaxSize || !digest.MatchString(m.SHA256) {
		return Manifest{}, errors.New("invalid release manifest")
	}
	return m, nil
}
