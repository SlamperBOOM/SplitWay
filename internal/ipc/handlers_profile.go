package ipc

import (
	"context"
	"encoding/json"
	"errors"

	"customvpnclient/internal/profile"
	"customvpnclient/internal/session"
)

// ProfileService is what the profile.* handlers need (profile.Repo in production).
type ProfileService interface {
	List() ([]profile.Profile, error)
	Import(content, sourceName string) (profile.Profile, error)
	Update(id string, u profile.Update) (profile.Profile, error)
	Delete(id string) error
}

// ProfileImportParams are the params of profile.import.
type ProfileImportParams struct {
	Content    string `json:"content"`
	SourceName string `json:"sourceName,omitempty"`
}

// Validate requires content.
func (p *ProfileImportParams) Validate() error {
	if p.Content == "" {
		return errors.New("content is required")
	}
	return nil
}

// ProfileUpdateParams are the params of profile.update.
type ProfileUpdateParams struct {
	ID         string          `json:"id"`
	Name       *string         `json:"name,omitempty"`
	PolicyID   *string         `json:"policyId,omitempty"`
	KillSwitch *bool           `json:"killSwitch,omitempty"`
	Settings   json.RawMessage `json:"settings,omitempty"`
	// FailoverProfileID: the backup profile (003 US8); "" clears it.
	FailoverProfileID *string `json:"failoverProfileId,omitempty"`
}

// Validate requires id.
func (p *ProfileUpdateParams) Validate() error { return requireID(p.ID) }

// IDParams are params holding only an id.
type IDParams struct {
	ID string `json:"id"`
}

// Validate requires id.
func (p *IDParams) Validate() error { return requireID(p.ID) }

func requireID(id string) error {
	if id == "" {
		return errors.New("id is required")
	}
	return nil
}

// ProfileInfo is a profile.list entry: the stored profile plus its server for display.
type ProfileInfo struct {
	profile.Profile
	Server string `json:"server,omitempty"`
}

// ProfileResult wraps one profile.
type ProfileResult struct {
	Profile profile.Profile `json:"profile"`
}

// RegisterProfile adds profile.list, profile.import, profile.update, and profile.delete. changed
// runs after a successful update, so a connected profile picks up a new policy or kill-switch
// setting (it reconnects with them).
func RegisterProfile(r *Router, svc ProfileService, changed func()) {
	Register(r, "profile.list", func(context.Context, Empty) ([]ProfileInfo, error) {
		ps, err := svc.List()
		out := make([]ProfileInfo, 0, len(ps))
		for _, p := range ps {
			out = append(out, ProfileInfo{Profile: p, Server: p.Server()})
		}
		return out, profileErr(err)
	})
	Register(r, "profile.import", func(_ context.Context, p ProfileImportParams) (ProfileResult, error) {
		pr, err := svc.Import(p.Content, p.SourceName)
		return ProfileResult{pr}, profileErr(err)
	})
	Register(r, "profile.update", func(_ context.Context, p ProfileUpdateParams) (ProfileResult, error) {
		if len(p.Settings) > 0 {
			// shortcut: settings edits need per-protocol revalidation; re-import instead until then.
			return ProfileResult{}, Errorf(CodeProfileInvalid, "editing settings is not supported yet; re-import the profile")
		}
		pr, err := svc.Update(p.ID, profile.Update{Name: p.Name, PolicyID: p.PolicyID, KillSwitch: p.KillSwitch, FailoverProfileID: p.FailoverProfileID})
		if err == nil {
			changed()
		}
		return ProfileResult{pr}, profileErr(err)
	})
	Register(r, "profile.delete", func(_ context.Context, p IDParams) (Empty, error) {
		return Empty{}, profileErr(svc.Delete(p.ID))
	})
}

func profileErr(err error) error {
	var inv *profile.InvalidError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &inv):
		return Errorf(CodeProfileInvalid, "%s", inv.Msg)
	case errors.Is(err, profile.ErrDuplicateName):
		return Errorf(CodeProfileDuplicate, "%s", err.Error())
	case errors.Is(err, profile.ErrNotFound):
		return Errorf(CodeNotFound, "%s", err.Error())
	}
	return err // becomes INTERNAL without details
}

// LatencyResult is the profile.latency result.
type LatencyResult struct {
	Results map[string]session.Latency `json:"results"`
}

// RegisterLatency adds profile.latency (003 US8): measure runs the probes (session.Manager.Latency).
func RegisterLatency(r *Router, measure func(context.Context) (map[string]session.Latency, error)) {
	Register(r, "profile.latency", func(ctx context.Context, _ Empty) (LatencyResult, error) {
		res, err := measure(ctx)
		return LatencyResult{res}, err
	})
}
