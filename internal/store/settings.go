package store

import (
	"fmt"
	"regexp"
	"slices"
	"sync"
	"time"
)

// Settings are the global settings (data-model "Settings"). Both switches are off by default
// (FR-024). The feature 003 fields are optional in the stored document; Get fills their
// defaults (contracts/ipc-additions.md), so settingsVersion stays 1.
type Settings struct {
	StartWithWindows  bool   `json:"startWithWindows"`
	ConnectOnStart    bool   `json:"connectOnStart"`
	LastProfileID     string `json:"lastProfileId,omitempty"`
	MuteNotifications bool   `json:"muteNotifications"`
	Language          string `json:"language"`        // "system", "en" or "ru"
	UpdateCheck       string `json:"updateCheck"`     // "unset" (not asked yet), "on" or "off"
	SkippedVersion    string `json:"skippedVersion"`  // empty or X.Y.Z
	LastUpdateCheck   string `json:"lastUpdateCheck"` // empty or RFC 3339
	PresetUpdates     bool   `json:"presetUpdates"`
	// KeepRunning: Quit leaves the service and the connection running, and the service starts
	// with Windows. Off: Quit disconnects and stops the service, the GUI starts it again, and
	// the service starts only on demand.
	KeepRunning bool `json:"keepRunning"`
}

var (
	Languages    = []string{"system", "en", "ru"}
	UpdateChecks = []string{"unset", "on", "off"}
	semver       = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
)

// Validate checks the values of the feature 003 fields.
func (s Settings) Validate() error {
	switch {
	case !slices.Contains(Languages, s.Language):
		return fmt.Errorf("language must be one of %v", Languages)
	case !slices.Contains(UpdateChecks, s.UpdateCheck):
		return fmt.Errorf("updateCheck must be one of %v", UpdateChecks)
	case s.SkippedVersion != "" && !semver.MatchString(s.SkippedVersion):
		return fmt.Errorf("skippedVersion %q is not a version X.Y.Z", s.SkippedVersion)
	}
	if s.LastUpdateCheck != "" {
		if _, err := time.Parse(time.RFC3339, s.LastUpdateCheck); err != nil {
			return fmt.Errorf("lastUpdateCheck %q is not an RFC 3339 time", s.LastUpdateCheck)
		}
	}
	return nil
}

const settingsDoc, settingsVersion = "settings", 1

// SettingsRepo reads and changes the settings document.
type SettingsRepo struct {
	Store *Store
	mu    sync.Mutex // serialises read-modify-write in Update
}

// Get returns the stored settings, or the defaults when none are stored.
func (r *SettingsRepo) Get() (Settings, error) {
	var s Settings
	_, err := r.Store.Load(settingsDoc, settingsVersion, &s)
	if s.Language == "" {
		s.Language = "system"
	}
	if s.UpdateCheck == "" {
		s.UpdateCheck = "unset"
	}
	return s, err
}

// Update applies change to the current settings and saves the result. If change returns an
// error, or the result is not valid, nothing is saved.
func (r *SettingsRepo) Update(change func(*Settings) error) (Settings, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, err := r.Get()
	if err != nil {
		return s, err
	}
	if err := change(&s); err != nil {
		return s, err
	}
	if err := s.Validate(); err != nil {
		return s, err
	}
	return s, r.Store.Save(settingsDoc, settingsVersion, s)
}

// LockForBackup serialises a settings snapshot with settings updates.
func (r *SettingsRepo) LockForBackup() func() {
	r.mu.Lock()
	return r.mu.Unlock
}

// RestoredSettings projects only portable preferences onto this installation.
// Old archives may omit the language or remember a profile deleted before export.
func (s Settings) RestoredSettings(in Settings, profiles map[string]bool) Settings {
	s.ConnectOnStart = in.ConnectOnStart
	s.MuteNotifications = in.MuteNotifications
	if in.Language != "" {
		s.Language = in.Language
	}
	s.LastProfileID = in.LastProfileID
	if !profiles[s.LastProfileID] {
		s.LastProfileID = ""
	}
	return s
}
