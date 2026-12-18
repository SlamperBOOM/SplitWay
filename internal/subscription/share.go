package subscription

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"

	"splitway/internal/profile"
)

// ShareInfo identifies the snapshot reviewed in the GUI and rechecked by the helper.
type ShareInfo struct {
	Name     string `json:"name"`
	Revision string `json:"revision"`
}

var errShareRead = errors.New("could not load the selected configuration")

// Share reads a fresh snapshot on every call. Metadata requests never open secrets.
// Each replacement in Secrets has a new opaque ref, included in the revision.
func (s *Service) Share(id, profileID, approved string) (ShareInfo, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, _, err := s.find(id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return ShareInfo{}, "", ErrNotFound
		}
		return ShareInfo{}, "", errShareRead
	}
	if profileID != "" {
		return s.shareMember(sub, profileID, approved)
	}
	info, err := shareInfo(sub.Title, sub, approved)
	if err != nil || approved == "" {
		return info, "", err
	}
	sec, err := s.Secrets.Get(sub.URLRef)
	if err != nil {
		return ShareInfo{}, "", errShareRead
	}
	raw, err := ValidateURL(sec["url"])
	if err != nil || raw != sec["url"] {
		return ShareInfo{}, "", errShareRead
	}
	return info, raw, nil
}

func shareInfo(name string, snapshot any, approved string) (ShareInfo, error) {
	b, err := json.Marshal(snapshot)
	if err != nil {
		return ShareInfo{}, errShareRead
	}
	digest := sha256.Sum256(b)
	revision := hex.EncodeToString(digest[:])
	if approved != "" && approved != revision {
		return ShareInfo{}, ErrNotFound
	}
	return ShareInfo{Name: name, Revision: revision}, nil
}

// Called under s.mu. Use the same locked view as backup restore so a
// concurrent profile edit cannot swap the confirmed settings or key.
func (s *Service) shareMember(sub Subscription, id, approved string) (ShareInfo, string, error) {
	if slices.Contains(sub.PendingRemoval, id) || (sub.TLSChange != nil && slices.Contains(sub.TLSChange.ProfileIDs, id)) {
		return ShareInfo{}, "", ErrNotFound
	}
	unlock := s.Profiles.LockForBackup()
	defer unlock()
	view := profile.Repo{Store: s.Profiles.Store}
	p, err := view.Get(id)
	if err != nil || p.SubscriptionID == "" || p.SubscriptionID != sub.ID {
		return ShareInfo{}, "", ErrNotFound
	}
	if !p.Protocol.IsProxy() {
		return ShareInfo{}, "", profile.ErrUnshareable
	}
	info, err := shareInfo(p.Name, []any{sub, p}, approved)
	if err != nil || approved == "" {
		return info, "", err
	}
	sec, err := s.Profiles.Secrets.Get(p.SecretRef)
	if err != nil {
		return ShareInfo{}, "", errShareRead
	}
	uri, err := profile.ExportShareLink(p, sec)
	return info, uri, err
}
