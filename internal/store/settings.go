package store

import "sync"

// Settings are the global settings (data-model "Settings"). Both switches are off by default
// (FR-024).
type Settings struct {
	StartWithWindows bool   `json:"startWithWindows"`
	ConnectOnStart   bool   `json:"connectOnStart"`
	LastProfileID    string `json:"lastProfileId,omitempty"`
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
	return s, err
}

// Update applies change to the current settings and saves the result. If change returns an
// error, nothing is saved.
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
	return s, r.Store.Save(settingsDoc, settingsVersion, s)
}
