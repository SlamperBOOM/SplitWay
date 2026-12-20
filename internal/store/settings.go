package store

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sync"
	"time"
)

// NotificationCategory identifies the event independently of the displayed language.
type NotificationCategory int

const (
	NotifyConnected NotificationCategory = iota
	NotifyDisconnected
	NotifyError
	NotifyFailover
	NotifyUpdate
)

var notificationKeys = [...]string{
	NotifyConnected:    "connected",
	NotifyDisconnected: "disconnected",
	NotifyError:        "error",
	NotifyFailover:     "failover",
	NotifyUpdate:       "update",
}

// NotificationFilter keeps Settings comparable and snapshots independent. Only
// stable keys cross IPC or reach disk, so the order of the constants is local.
type NotificationFilter [len(notificationKeys)]bool

func (f NotificationFilter) MarshalJSON() ([]byte, error) {
	keys := make([]string, 0, len(f))
	for i, disabled := range f {
		if disabled {
			keys = append(keys, notificationKeys[i])
		}
	}
	return json.Marshal(keys)
}

func (f *NotificationFilter) UnmarshalJSON(data []byte) error {
	var keys []string
	if err := json.Unmarshal(data, &keys); err != nil {
		return err
	}
	var next NotificationFilter
	for _, key := range keys {
		i := slices.Index(notificationKeys[:], key)
		if i < 0 || next[i] {
			return fmt.Errorf("unknown or duplicate notification category")
		}
		next[i] = true
	}
	*f = next
	return nil
}

// AllowsNotification applies the master switch without losing category choices.
func (s Settings) AllowsNotification(category NotificationCategory) bool {
	return !s.MuteNotifications && !s.DisabledNotifications[category]
}

// Settings are the global settings (data-model "Settings"). Both switches are off by default
// (FR-024). The feature 003 fields are optional in the stored document; Get fills their
// defaults (contracts/ipc-additions.md), so settingsVersion stays 1.
type Settings struct {
	StartWithWindows      bool               `json:"startWithWindows"`
	ConnectOnStart        bool               `json:"connectOnStart"`
	LastProfileID         string             `json:"lastProfileId,omitempty"`
	MuteNotifications     bool               `json:"muteNotifications"`
	DisabledNotifications NotificationFilter `json:"disabledNotifications,omitzero"`
	Language              string             `json:"language"`           // "system", "en" or "ru"
	UpdateCheck           string             `json:"updateCheck"`        // "unset" (not asked yet), "on" or "off"
	AutoDownload          bool               `json:"autoDownload"`       // local opt-in, effective only when updateCheck is on
	SkippedVersion        string             `json:"skippedVersion"`     // empty or X.Y.Z
	LastUpdateCheck       string             `json:"lastUpdateCheck"`    // empty or RFC 3339
	LastUpdateSuccess     string             `json:"lastUpdateSuccess"`  // empty on legacy clients, even with LastUpdateCheck
	UpdateFailureCount    int                `json:"updateFailureCount"` // 2 means two or more consecutive failures
	UpdateRetryAfter      string             `json:"updateRetryAfter"`   // UTC deadline supplied by GitHub
	PresetUpdates         bool               `json:"presetUpdates"`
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

func validUpdateTime(value string) bool {
	if value == "" {
		return true
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return false
	}
	_, offset := t.Zone()
	return offset == 0
}

// Validate checks stored preferences and the local release check schedule.
func (s Settings) Validate() error {
	switch {
	case !slices.Contains(Languages, s.Language):
		return fmt.Errorf("language must be one of %v", Languages)
	case !slices.Contains(UpdateChecks, s.UpdateCheck):
		return fmt.Errorf("updateCheck must be one of %v", UpdateChecks)
	case s.SkippedVersion != "" && !semver.MatchString(s.SkippedVersion):
		return fmt.Errorf("skippedVersion %q is not a version X.Y.Z", s.SkippedVersion)
	case !validUpdateTime(s.LastUpdateSuccess):
		return fmt.Errorf("lastUpdateSuccess must be empty or an RFC 3339 time in UTC")
	case !validUpdateTime(s.UpdateRetryAfter):
		return fmt.Errorf("updateRetryAfter must be empty or an RFC 3339 time in UTC")
	case s.UpdateFailureCount < 0 || s.UpdateFailureCount > 2:
		return fmt.Errorf("updateFailureCount must be 0, 1 or 2")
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
	s.DisabledNotifications = in.DisabledNotifications
	if in.Language != "" {
		s.Language = in.Language
	}
	s.LastProfileID = in.LastProfileID
	if !profiles[s.LastProfileID] {
		s.LastProfileID = ""
	}
	return s
}
