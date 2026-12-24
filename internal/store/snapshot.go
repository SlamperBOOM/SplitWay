package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

// Only the documents in a backup switch generations. Subscription URLs, network
// recovery state and other unrelated documents always keep their original paths.
var snapshotDocs = []string{"profiles", "policies", "rulelists", settingsDoc}

func snapshotDocument(name string) bool { return slices.Contains(snapshotDocs, name) }

const (
	currentFile = "restore.current"
	journalFile = "restore.pending"
)

// restoreJournal contains only generated identifiers. It is durable before the
// first staged blob and survives until the last obsolete blob has been deleted.
type restoreJournal struct {
	Previous, Next string
	Added, Retired []string
}

func (s *Store) snapshotDir(id string) string { return filepath.Join(s.Dir, "snapshot-"+id) }

// Empty means a legacy store. A damaged pointer must never expose an old snapshot.
func (s *Store) currentSnapshot() (string, error) {
	b, err := os.ReadFile(filepath.Join(s.Dir, currentFile)) // #nosec G304 -- fixed file
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !refPattern.Match(b) {
		return "", errors.New("store: invalid active snapshot")
	}
	return string(b), nil
}

// PublishRestore persists all four documents and their fresh encrypted blobs
// before switching a single pointer. The caller serialises repository edits
// from the first snapshot read through this call. build writes only to stage.
func (s *Store) PublishRestore(keys *Secrets, added map[string]map[string]string, retired []string, build func(stage *Store) error) error {
	return s.publishRestore(keys, added, retired, build, func(path string, b []byte) error {
		return writeAtomic(path, b, false)
	})
}

func (s *Store) publishRestore(keys *Secrets, added map[string]map[string]string, retired []string, build func(*Store) error, commit func(string, []byte) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.recoverRestore(keys); err != nil {
		return fmt.Errorf("store: unfinished restore: %w", err)
	}
	current, err := s.currentSnapshot()
	if err != nil {
		return err
	}
	j := restoreJournal{Previous: current, Next: NewID(), Retired: retired}
	for ref := range added {
		path, err := keys.path(ref)
		if err != nil {
			return err
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return errors.New("store: secret reference unavailable")
		}
		j.Added = append(j.Added, ref)
	}
	for _, ref := range retired {
		if _, reused := added[ref]; reused || !refPattern.MatchString(ref) {
			return errors.New("store: invalid retired secret")
		}
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(j)
	if err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(s.Dir, journalFile), raw, false); err != nil {
		return err
	}
	// The pointer alone determines success. Failed cleanup is retried at
	// startup and before the next restore, never reported as a failed import.
	defer func() { _ = s.recoverRestore(keys) }()
	for ref, values := range added {
		if err := keys.put(ref, values); err != nil {
			return err
		}
	}
	stage := New(s.snapshotDir(j.Next))
	stage.DocumentKey = s.DocumentKey
	if err := build(stage); err != nil {
		return err
	}
	for _, name := range snapshotDocs {
		if ok, err := stage.Load(name, math.MaxInt, new(json.RawMessage)); err != nil || !ok {
			return fmt.Errorf("store: incomplete snapshot: %s", name)
		}
	}
	return commit(filepath.Join(s.Dir, currentFile), []byte(j.Next))
}

// RecoverRestore discards interrupted staging or finishes committed cleanup.
// It only deletes blobs explicitly recorded for the inactive generation.
func (s *Store) RecoverRestore(keys *Secrets) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recoverRestore(keys)
}

func (s *Store) recoverRestore(keys *Secrets) error {
	if err := cleanRestoreTemps(s.Dir, map[string]bool{currentFile: true, journalFile: true}); err != nil {
		return err
	}
	path := filepath.Join(s.Dir, journalFile)
	b, err := os.ReadFile(path) // #nosec G304 -- fixed file
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var j restoreJournal
	if err := json.Unmarshal(b, &j); err != nil {
		return err
	}
	if !refPattern.MatchString(j.Next) || j.Previous == j.Next || (j.Previous != "" && !refPattern.MatchString(j.Previous)) {
		return errors.New("store: invalid restore journal")
	}
	current, err := s.currentSnapshot()
	if err != nil {
		return err
	}
	var obsolete string
	var refs []string
	switch current {
	case j.Previous:
		obsolete, refs = j.Next, j.Added
	case j.Next:
		obsolete, refs = j.Previous, j.Retired
	default:
		return errors.New("store: active snapshot does not match pending restore")
	}
	if len(j.Added) > 0 {
		names := make(map[string]bool, len(j.Added))
		for _, ref := range j.Added {
			if !refPattern.MatchString(ref) {
				return errors.New("store: invalid staged secret reference")
			}
			names[ref+".bin"] = true
		}
		if err := cleanRestoreTemps(keys.Dir, names); err != nil {
			return err
		}
	}
	for _, ref := range refs {
		if err := keys.Delete(ref); err != nil {
			return err
		}
	}
	if obsolete != "" {
		if err := os.RemoveAll(s.snapshotDir(obsolete)); err != nil {
			return err
		}
	} else {
		// First commit replaces legacy documents. Never remove the data root.
		for _, name := range snapshotDocs {
			for _, ext := range []string{".json", ".json.bak"} {
				if err := os.Remove(filepath.Join(s.Dir, name+ext)); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
		}
	}
	return os.Remove(path)
}

// writeAtomic can leave a temporary file if the process stops mid-write.
// Restrict cleanup to the two marker files and this restore's new blobs.
var restoreTemp = regexp.MustCompile(`^(.+)\.[0-9]+\.tmp$`)

func cleanRestoreTemps(dir string, names map[string]bool) error {
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, f := range files {
		m := restoreTemp.FindStringSubmatch(f.Name())
		if len(m) == 2 && names[m[1]] && !f.IsDir() {
			if err := os.Remove(filepath.Join(dir, f.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}
