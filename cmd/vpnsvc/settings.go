package main

import (
	"context"
	"log/slog"
	"time"

	"customvpnclient/internal/session"
	"customvpnclient/internal/store"
)

// rememberLast records each profile the user connects as lastProfileId, which connect-on-start
// uses (FR-024).
type rememberLast struct {
	*session.Manager
	settings *store.SettingsRepo
	log      *slog.Logger
}

func (r rememberLast) Connect(profileID string) error {
	if err := r.Manager.Connect(profileID); err != nil {
		return err
	}
	if _, err := r.settings.Update(func(s *store.Settings) error { s.LastProfileID = profileID; return nil }); err != nil {
		r.log.Warn("saving last profile failed", "err", err)
	}
	return nil
}

// connectOnStart connects the last used profile when "connect on start" is on. It returns the
// profile it started connecting, or "" if it started none.
func connectOnStart(settings *store.SettingsRepo, connect func(profileID string) error) (string, error) {
	s, err := settings.Get()
	if err != nil || !s.ConnectOnStart || s.LastProfileID == "" {
		return "", err
	}
	return s.LastProfileID, connect(s.LastProfileID)
}

// startRetry repeats a failed connect-on-start: at boot a connect can time out while Windows is
// still bringing up drivers (lab 2026-11-29: the TUN adapter took over 30 s). It stops once the
// session connects or the user acts (connects, disconnects, or picks another profile).
type startRetry struct {
	status  func() session.Status
	connect func(profileID string) error
	tries   int           // attempts in total, the first included
	pause   time.Duration // between a failure and the next attempt
	poll    time.Duration
	log     *slog.Logger
}

func (r startRetry) run(ctx context.Context, profileID string) {
	failedAgain := func() bool {
		s := r.status()
		return s.State == session.Disconnected && s.ProfileID == profileID && s.LastError != nil
	}
	for try := 1; ; try++ {
		for st := r.status().State; st != session.Connected && st != session.Disconnected; st = r.status().State {
			if !sleep(ctx, r.poll) {
				return
			}
		}
		if try >= r.tries || !failedAgain() || !sleep(ctx, r.pause) || !failedAgain() {
			return
		}
		r.log.Info("connect on start: retrying", "attempt", try+1, "lastError", r.status().LastError.Code)
		if err := r.connect(profileID); err != nil {
			r.log.Warn("connect on start failed", "err", err)
			return
		}
	}
}

// sleep waits d and reports false if ctx ended first.
func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
