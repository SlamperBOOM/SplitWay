package ipc

import (
	"context"

	"splitway/internal/store"
)

// SettingsParams are the params of settings.set; an omitted field keeps its value.
type SettingsParams struct {
	StartWithWindows      *bool                     `json:"startWithWindows,omitempty"`
	ConnectOnStart        *bool                     `json:"connectOnStart,omitempty"`
	MuteNotifications     *bool                     `json:"muteNotifications,omitempty"`
	DisabledNotifications *store.NotificationFilter `json:"disabledNotifications,omitempty"`
	Language              *string                   `json:"language,omitempty"`
	UpdateCheck           *string                   `json:"updateCheck,omitempty"`
	AutoDownload          *bool                     `json:"autoDownload,omitempty"`
	SkippedVersion        *string                   `json:"skippedVersion,omitempty"`
	LastUpdateCheck       *string                   `json:"lastUpdateCheck,omitempty"`
	LastUpdateSuccess     *string                   `json:"lastUpdateSuccess,omitempty"`
	UpdateFailureCount    *int                      `json:"updateFailureCount,omitempty"`
	UpdateRetryAfter      *string                   `json:"updateRetryAfter,omitempty"`
	PresetUpdates         *bool                     `json:"presetUpdates,omitempty"`
	KeepRunning           *bool                     `json:"keepRunning,omitempty"`
}

// Validate checks the given values against the defaults, so a bad value is BAD_REQUEST.
func (p *SettingsParams) Validate() error {
	s := store.Settings{Language: "system", UpdateCheck: "unset"}
	p.apply(&s)
	return s.Validate()
}

// apply copies every given field except startWithWindows and keepRunning, which change
// Windows first.
func (p *SettingsParams) apply(s *store.Settings) {
	set := func(dst *bool, v *bool) {
		if v != nil {
			*dst = *v
		}
	}
	str := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	set(&s.ConnectOnStart, p.ConnectOnStart)
	set(&s.MuteNotifications, p.MuteNotifications)
	if p.DisabledNotifications != nil {
		s.DisabledNotifications = *p.DisabledNotifications
	}
	set(&s.PresetUpdates, p.PresetUpdates)
	set(&s.AutoDownload, p.AutoDownload)
	str(&s.Language, p.Language)
	str(&s.UpdateCheck, p.UpdateCheck)
	str(&s.SkippedVersion, p.SkippedVersion)
	str(&s.LastUpdateCheck, p.LastUpdateCheck)
	str(&s.LastUpdateSuccess, p.LastUpdateSuccess)
	str(&s.UpdateRetryAfter, p.UpdateRetryAfter)
	if p.UpdateFailureCount != nil {
		s.UpdateFailureCount = *p.UpdateFailureCount
	}
}

// RegisterSettings adds settings.get and settings.set (FR-024). autostart adds or removes the
// GUI logon entry and startType makes the service start automatically or on demand
// (keepRunning); each runs before the change is saved, so a failure leaves both unchanged.
func RegisterSettings(r *Router, repo *store.SettingsRepo, autostart, startType func(on bool) error) {
	Register(r, "settings.get", func(context.Context, Empty) (store.Settings, error) {
		return repo.Get()
	})
	Register(r, "settings.set", func(_ context.Context, p SettingsParams) (store.Settings, error) {
		return repo.Update(func(s *store.Settings) error {
			if p.StartWithWindows != nil && *p.StartWithWindows != s.StartWithWindows {
				if err := autostart(*p.StartWithWindows); err != nil {
					return err
				}
				s.StartWithWindows = *p.StartWithWindows
			}
			if p.KeepRunning != nil && *p.KeepRunning != s.KeepRunning {
				if err := startType(*p.KeepRunning); err != nil {
					return err
				}
				s.KeepRunning = *p.KeepRunning
			}
			p.apply(s)
			return nil
		})
	})
}
