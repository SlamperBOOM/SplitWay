package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

// Protector encrypts secret blobs (DPAPI in production).
type Protector interface {
	Protect([]byte) ([]byte, error)
	Unprotect([]byte) ([]byte, error)
}

// Secrets stores secret values as encrypted blobs in Dir, addressed by opaque refs. Profiles
// hold only the ref (FR-019).
type Secrets struct {
	Dir    string
	P      Protector
	Secure func(dir string) error // restricts Dir to SYSTEM/Administrators; nil in tests
}

var refPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func (s *Secrets) path(ref string) (string, error) {
	if !refPattern.MatchString(ref) {
		return "", errors.New("store: invalid secret ref")
	}
	return filepath.Join(s.Dir, ref+".bin"), nil
}

// Put encrypts values and returns a new ref.
func (s *Secrets) Put(values map[string]string) (string, error) {
	ref := NewID()
	return ref, s.put(ref, values)
}

// put writes a blob whose fresh ref can be journalled before its first disk write.
func (s *Secrets) put(ref string, values map[string]string) error {
	p, err := s.path(ref)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	if s.Secure != nil {
		if err := s.Secure(s.Dir); err != nil {
			return fmt.Errorf("store: securing secrets dir: %w", err)
		}
	}
	plain, err := json.Marshal(values)
	if err != nil {
		return err
	}
	enc, err := s.P.Protect(plain)
	clear(plain)
	if err != nil {
		return err
	}
	return writeAtomic(p, enc, false)
}

// Get decrypts the values behind ref.
func (s *Secrets) Get(ref string) (map[string]string, error) {
	p, err := s.path(ref)
	if err != nil {
		return nil, err
	}
	enc, err := os.ReadFile(p) // #nosec G304 -- ref validated
	if err != nil {
		return nil, err
	}
	plain, err := s.P.Unprotect(enc)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	var values map[string]string
	return values, json.Unmarshal(plain, &values)
}

// Delete removes the blob behind ref; deleting a missing blob is not an error.
func (s *Secrets) Delete(ref string) error {
	p, err := s.path(ref)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
