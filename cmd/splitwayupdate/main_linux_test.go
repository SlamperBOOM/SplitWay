//go:build linux && !android && splitwaylab

package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"splitway/internal/selfupdate"
)

func TestSignedUpdateEnvelope(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const version = "99.2.1"
	packageBytes := []byte("disposable update fixture")
	m := selfupdate.Manifest{File: selfupdate.DebianFile(version), Version: version, Size: int64(len(packageBytes)), SHA256: fmt.Sprintf("%x", sha256.Sum256(packageBytes))}
	body, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if len(body) > selfupdate.MaxManifest {
		t.Fatal("manifest too long")
	}
	frame := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	frame = append(frame, body...)
	frame = append(frame, ed25519.Sign(key, body)...)
	frame = append(frame, packageBytes...)
	var dst bytes.Buffer
	if err := readUpdate(bytes.NewReader(frame), &dst, version, pub); err != nil || !bytes.Equal(dst.Bytes(), packageBytes) {
		t.Fatal("valid signed archive did not round-trip")
	}
	for _, test := range []struct {
		name    string
		data    []byte
		version string
		key     ed25519.PublicKey
	}{
		{"different key", frame, version, selfupdate.PublicKey()},
		{"wrong version", frame, "99.2.0", pub},
		{"missing length", frame[:3], version, pub},
		{"oversized manifest", binary.BigEndian.AppendUint32(nil, selfupdate.MaxManifest+1), version, pub},
		{"short signature", frame[:len(body)+5], version, pub},
		{"truncated file", frame[:len(frame)-1], version, pub},
		{"trailing data", append(bytes.Clone(frame), 0), version, pub},
	} {
		if readUpdate(bytes.NewReader(test.data), io.Discard, test.version, test.key) == nil {
			t.Errorf("accepted %s", test.name)
		}
	}
	altered := bytes.Clone(frame)
	altered[len(altered)-1] ^= 1
	if readUpdate(bytes.NewReader(altered), io.Discard, version, pub) == nil {
		t.Fatal("accepted altered content")
	}
	for _, bad := range []string{"", "1.2", "01.2.3", "-1.0.0", "1.0.2\n", "../2.0.0"} {
		if _, err := readVersion(bytes.NewReader(append([]byte{byte(len(bad))}, bad...))); err == nil {
			t.Fatal("bad version")
		}
	}
	if got, err := readVersion(bytes.NewBufferString("\x0699.2.1")); err != nil || got != version {
		t.Fatal("stable version")
	}
	if err := apply(version, bytes.NewReader(frame), func() error { t.Fatal("untrusted package requested admin authentication"); return errCancelled }); err == nil {
		t.Fatal("untrusted update")
	}
}

// Use dpkg itself to validate the local package format, without installing
// a fixture or interacting with the user's authentication agent.
func TestDebianUpgradeRules(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("this lab must run as an ordinary user")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "DEBIAN")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	// dpkg-deb requires an accessible DEBIAN directory. Its private parent remains 0700.
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	} // #nosec G302 -- only metadata for the empty package.
	pkg := filepath.Join(t.TempDir(), "candidate.deb")
	build := func(name, arch, version string) {
		data := fmt.Sprintf("Package: %s\nVersion: %s\nArchitecture: %s\nMaintainer: QA <qa@localhost>\nDescription: empty test package\n", name, version, arch)
		if err := os.WriteFile(filepath.Join(dir, "control"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("/usr/bin/dpkg-deb", "--build", "--root-owner-group", root, pkg) // #nosec G204 -- private temporary paths, no installation.
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
	}
	const version = "99.1.0"
	build("splitway", "amd64", version)
	if verifyCandidate(pkg, version) != nil {
		t.Fatal("upgrade not recognized")
	}
	if verifyCandidate(pkg, "99.2.0") == nil {
		t.Fatal("unmatched control file version")
	}
	build("splitway", "amd64", "0.0.1")
	if verifyCandidate(pkg, "0.0.1") == nil {
		t.Fatal("downgrade allowed")
	}
	build("splitway", "arm64", version)
	if verifyCandidate(pkg, version) == nil {
		t.Fatal("wrong architecture")
	}
	build("otherapp", "amd64", version)
	if verifyCandidate(pkg, version) == nil {
		t.Fatal("wrong application")
	}
}
