package engine

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// ErrIntegrity means a sidecar binary is unknown or does not match engines.lock.
var ErrIntegrity = errors.New("engine binary integrity check failed")

// Lock is engines/engines.lock: pinned sidecar engines.
type Lock struct {
	Engines []LockEntry `json:"engines"`
}

// LockEntry pins one downloadable artifact. SHA256 is the hash of the file at URL;
// Binaries maps executable base names inside an archive to their own hashes.
type LockEntry struct {
	Name        string            `json:"name"`
	Version     string            `json:"version"`
	URL         string            `json:"url"`
	SHA256      string            `json:"sha256"`
	License     string            `json:"license"`
	Provisional bool              `json:"provisional,omitempty"`
	Binaries    map[string]string `json:"binaries,omitempty"`
	Note        string            `json:"note,omitempty"`
}

// LoadLock reads and strictly decodes engines.lock.
func LoadLock(p string) (Lock, error) {
	var l Lock
	b, err := os.ReadFile(p) // #nosec G304 -- trusted build/install path
	if err != nil {
		return l, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		return l, fmt.Errorf("engines.lock: %w", err)
	}
	return l, nil
}

// HashFile returns the lowercase hex SHA-256 of a file, or "" if it cannot be read.
func HashFile(p string) string {
	f, err := os.Open(p) // #nosec G304 -- caller-controlled trusted path
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// VerifyBinary re-hashes the executable at p and checks it against the lock.
// Call before every sidecar launch (contracts/engine-adapter.md rule 6).
func (l Lock) VerifyBinary(p string) error {
	if _, err := os.Stat(p); err != nil {
		return err
	}
	base := strings.ToLower(filepath.Base(p))
	want := ""
	for _, e := range l.Engines {
		for name, h := range e.Binaries {
			if strings.ToLower(name) == base {
				want = h
			}
		}
		if len(e.Binaries) == 0 && strings.ToLower(path.Base(e.URL)) == base {
			want = e.SHA256
		}
	}
	if want == "" {
		return fmt.Errorf("%w: %s is not pinned in engines.lock", ErrIntegrity, base)
	}
	if got := HashFile(p); got != strings.ToLower(want) {
		return fmt.Errorf("%w: %s hash %s, want %s", ErrIntegrity, base, got, want)
	}
	return nil
}
