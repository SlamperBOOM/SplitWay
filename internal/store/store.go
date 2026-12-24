package store

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
)

// ErrUnsupportedVersion means a file was written by a newer schema than this build knows.
var ErrUnsupportedVersion = errors.New("store: unsupported schema version")

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Store keeps versioned JSON documents, one file per name: {"schemaVersion": N, "data": ...}.
// Writes are atomic (temp file + rename) and the previous version is kept as name.json.bak.
type Store struct {
	Dir string
	// DocumentKey optionally encrypts a whole document, including nested
	// protocol options such as WebSocket paths. Nil preserves plain JSON.
	DocumentKey func(name string) Protector
	mu          sync.Mutex
}

// New returns a store rooted at dir.
func New(dir string) *Store { return &Store{Dir: dir} }

type envelope struct {
	SchemaVersion int             `json:"schemaVersion"`
	Data          json.RawMessage `json:"data"`
}

func (s *Store) path(name string) (string, error) {
	if !validName.MatchString(name) {
		return "", fmt.Errorf("store: invalid document name %q", name)
	}
	dir := s.Dir
	if snapshotDocument(name) {
		active, err := s.currentSnapshot()
		if err != nil {
			return "", err
		}
		if active != "" {
			dir = s.snapshotDir(active)
		}
	}
	return filepath.Join(dir, name+".json"), nil
}

// Save writes v as version `version` of document name.
func (s *Store) Save(name string, version int, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if key := s.documentKey(name); key != nil {
		defer clear(data)
		sealed, err := key.Protect(data)
		if err != nil {
			return err
		}
		data, err = json.Marshal(sealed)
		if err != nil {
			return err
		}
	}
	b, err := json.MarshalIndent(envelope{SchemaVersion: version, Data: data}, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.path(name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	return writeAtomic(p, b, true)
}

// writeAtomic writes b to p through a synced temp file; with backup, the current p becomes p.bak.
func writeAtomic(p string, b []byte, backup bool) error {
	tmp, err := os.CreateTemp(filepath.Dir(p), filepath.Base(p)+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if backup {
		cur, err := os.ReadFile(p) // #nosec G304 -- validated name
		if err == nil && json.Valid(cur) {
			_ = os.WriteFile(p+".bak", cur, 0o600) //nolint:gosec // p built from a validated name
		}
	}
	if err := os.Rename(tmpName, p); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// Load reads document name into v. found is false if no file exists. A file with a schema
// newer than maxVersion returns ErrUnsupportedVersion; a corrupt file falls back to the
// previous version.
func (s *Store) Load(name string, maxVersion int, v any) (found bool, err error) {
	version, err := s.LoadVersion(name, maxVersion, v)
	return version > 0, err
}

// LoadVersion is Load that also returns the schema version read, 0 when no file exists, so a
// caller can convert an older document.
func (s *Store) LoadVersion(name string, maxVersion int, v any) (version int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.path(name)
	if err != nil {
		return 0, err
	}
	key := s.documentKey(name)
	version, err = loadFile(p, maxVersion, v, key)
	if errors.Is(err, os.ErrNotExist) && p == filepath.Join(s.Dir, name+".json") {
		return 0, nil
	}
	if err == nil || errors.Is(err, ErrUnsupportedVersion) {
		return version, err
	}
	if bv, berr := loadFile(p+".bak", maxVersion, v, key); berr == nil {
		return bv, nil
	}
	return 0, fmt.Errorf("store: %s is corrupt and has no usable backup: %w", name, err)
}

func (s *Store) documentKey(name string) Protector {
	if s.DocumentKey == nil {
		return nil
	}
	return s.DocumentKey(name)
}

func loadFile(p string, maxVersion int, v any, key Protector) (int, error) {
	b, err := os.ReadFile(p) // #nosec G304 -- validated name
	if err != nil {
		return 0, err
	}
	var env envelope
	if err := json.Unmarshal(b, &env); err != nil {
		return 0, err
	}
	if env.SchemaVersion < 1 {
		return 0, errors.New("schemaVersion missing")
	}
	if env.SchemaVersion > maxVersion {
		return 0, fmt.Errorf("%w: file has %d, this build supports up to %d", ErrUnsupportedVersion, env.SchemaVersion, maxVersion)
	}
	if key != nil {
		var sealed []byte
		if err := json.Unmarshal(env.Data, &sealed); err != nil {
			return 0, err
		}
		plain, err := key.Unprotect(sealed)
		if err != nil {
			return 0, err
		}
		defer clear(plain)
		env.Data = plain
	}
	return env.SchemaVersion, json.Unmarshal(env.Data, v)
}

// Delete removes document name and its backup; a missing document is not an error.
func (s *Store) Delete(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.path(name)
	if err != nil {
		return err
	}
	for _, f := range []string{p, p + ".bak"} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// NewID returns a random UUID v4.
func NewID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
