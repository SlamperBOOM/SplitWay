package ipc

import (
	"context"
	"errors"

	"customvpnclient/internal/profile"
	"customvpnclient/internal/session"
)

// SessionService is what the session.* handlers need (session.Manager in production).
type SessionService interface {
	Connect(profileID string) error
	Disconnect() error
	CancelReconnect() error
	Status() session.Status
}

// ConnectParams are the params of session.connect.
type ConnectParams struct {
	ProfileID string `json:"profileId"`
}

// Validate requires profileId.
func (p *ConnectParams) Validate() error {
	if p.ProfileID == "" {
		return errors.New("profileId is required")
	}
	return nil
}

// RegisterSession adds session.connect, session.disconnect, session.cancelReconnect, and
// session.status. Progress and
// traffic arrive as session.state and session.traffic events published by the manager.
func RegisterSession(r *Router, svc SessionService) {
	Register(r, "session.connect", func(_ context.Context, p ConnectParams) (Empty, error) {
		err := svc.Connect(p.ProfileID)
		if errors.Is(err, profile.ErrNotFound) {
			return Empty{}, Errorf(CodeNotFound, "profile not found")
		}
		return Empty{}, err
	})
	Register(r, "session.disconnect", func(context.Context, Empty) (Empty, error) {
		return Empty{}, svc.Disconnect()
	})
	Register(r, "session.cancelReconnect", func(context.Context, Empty) (Empty, error) {
		return Empty{}, svc.CancelReconnect()
	})
	Register(r, "session.status", func(context.Context, Empty) (session.Status, error) {
		return svc.Status(), nil
	})
}
