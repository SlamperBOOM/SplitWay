package session

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"

	"splitway/internal/platform/windows"
	"splitway/internal/store"
)

// The service owns this directory. Leave unrelated diagnostic files alone.
var temporaryConfig = regexp.MustCompile(`^(sing-box|latency-[0-9]+)\.json$`)

const snapshotDoc = "netsnapshot"
const snapshotVersion = 1

// SaveSnapshot persists the pre-connect network state before the session changes it, so a
// crash can be repaired on the next start (FR-018).
func SaveSnapshot(st *store.Store, s windows.DNSSnapshot) error {
	return st.Save(snapshotDoc, snapshotVersion, s)
}

// LoadSnapshot returns the persisted snapshot, or nil if none exists.
func LoadSnapshot(st *store.Store) (*windows.DNSSnapshot, error) {
	var s windows.DNSSnapshot
	found, err := st.Load(snapshotDoc, snapshotVersion, &s)
	if err != nil || !found {
		return nil, err
	}
	return &s, nil
}

// ClearSnapshot removes the persisted snapshot after a clean restore.
func ClearSnapshot(st *store.Store) error { return st.Delete(snapshotDoc) }

// Recovery repairs state left by a crash: stale filters, leftover adapters, changed DNS.
// It runs at service start and from `vpnsvc --repair`.
type Recovery struct {
	WorkDir  string
	Filters  windows.FilterManager
	Adapters windows.AdapterManager
	DNS      windows.DNSManager
	Store    *store.Store
	Log      *slog.Logger
}

// Run performs every step even if one fails and returns all errors joined.
func (r Recovery) Run() error {
	log := r.Log
	if log == nil {
		log = slog.Default()
	}
	var errs []error
	if r.WorkDir != "" {
		entries, err := os.ReadDir(r.WorkDir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
		for _, entry := range entries {
			if entry.IsDir() || !temporaryConfig.MatchString(entry.Name()) {
				continue
			}
			if err := os.Remove(filepath.Join(r.WorkDir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, fmt.Errorf("remove stale data plane configuration: %w", err))
			}
		}
	}
	if err := r.Filters.RemoveAll(); err != nil {
		errs = append(errs, fmt.Errorf("remove filters: %w", err))
	}
	removed, err := r.Adapters.RemoveStale()
	if err != nil {
		errs = append(errs, fmt.Errorf("remove adapters: %w", err))
	}
	if len(removed) > 0 {
		log.Info("recovery removed stale adapters", "count", len(removed))
	}
	snap, err := LoadSnapshot(r.Store)
	switch {
	case err != nil:
		errs = append(errs, fmt.Errorf("load network snapshot: %w", err))
	case snap != nil:
		if err := r.DNS.Restore(*snap); err != nil {
			errs = append(errs, fmt.Errorf("restore DNS: %w", err))
		} else if err := ClearSnapshot(r.Store); err != nil {
			errs = append(errs, fmt.Errorf("clear snapshot: %w", err))
		} else {
			log.Info("recovery restored network state")
		}
	}
	return errors.Join(errs...)
}
