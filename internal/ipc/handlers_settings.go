package ipc

import (
	"context"

	"customvpnclient/internal/store"
)

// SettingsParams are the params of settings.set; an omitted field keeps its value.
type SettingsParams struct {
	StartWithWindows *bool `json:"startWithWindows,omitempty"`
	ConnectOnStart   *bool `json:"connectOnStart,omitempty"`
}

// RegisterSettings adds settings.get and settings.set (FR-024). autostart adds or removes the
// GUI logon entry; it runs before the change is saved, so a failure leaves both unchanged.
func RegisterSettings(r *Router, repo *store.SettingsRepo, autostart func(on bool) error) {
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
			if p.ConnectOnStart != nil {
				s.ConnectOnStart = *p.ConnectOnStart
			}
			return nil
		})
	})
}
