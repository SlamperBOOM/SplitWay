package profile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"

	"splitway/internal/store"
)

// ApplySubscription stores a subscription refresh in one save (003 US11): update replaces the
// protocol, settings and secrets of existing profiles (name, policy, kill switch and backup
// stay), add creates profiles of the subscription, remove deletes profiles. Secrets are stored
// first and the replaced ones deleted after the save, so no saved profile points at a missing blob.
func (r *Repo) ApplySubscription(subID string, update map[string]Parsed, add []Parsed, remove []string) error {
	return r.ApplyConfirmedSubscription(subID, update, add, remove, "")
}

// TLSChange identifies the exact set of profiles and settings requiring consent.
// The digest covers non-secret transport settings only.
type TLSChange struct {
	Revision   string   `json:"revision"`
	ProfileIDs []string `json:"profileIds"`
}

func (*TLSChange) Error() string {
	return "the provider requested weaker TLS verification; review this change before updating"
}

func checkTLSChanges(ps []Profile, subID string, update map[string]Parsed, approved string) error {
	var change TLSChange
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, p := range ps {
		in, ok := update[p.ID]
		if !ok || p.SubscriptionID != subID {
			continue
		}
		var old ProxySettings
		if err := json.Unmarshal(p.Settings, &old); err != nil {
			return err
		}
		next, ok := in.Settings.(ProxySettings)
		if !ok {
			return invalid("expected proxy settings in subscription")
		}
		if old.Insecure || (!next.Insecure && (old.Security == "" || next.Security != "")) {
			continue
		}
		change.ProfileIDs = append(change.ProfileIDs, p.ID)
		if err := enc.Encode([]any{p.ID, old, next}); err != nil {
			return err
		}
	}
	if len(change.ProfileIDs) > 0 {
		change.Revision = hex.EncodeToString(h.Sum(nil))
		if approved != change.Revision {
			return &change
		}
	}
	return nil
}

// ApplyConfirmedSubscription checks any one-time TLS consent under the same lock
// as replacement, before creating or deleting a single secret.
func (r *Repo) ApplyConfirmedSubscription(subID string, update map[string]Parsed, add []Parsed, remove []string, approved string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	ps, err := r.load()
	if err != nil {
		return err
	}
	if err := checkTLSChanges(ps, subID, update, approved); err != nil {
		return err
	}
	var newRefs, oldRefs []string
	undo := func() {
		for _, ref := range newRefs {
			_ = r.Secrets.Delete(ref)
		}
	}
	put := func(p *Profile, parsed Parsed) error {
		settings, err := json.Marshal(parsed.Settings)
		if err != nil {
			return err
		}
		p.Protocol, p.Settings, p.SecretRef = parsed.Protocol, settings, ""
		if len(parsed.Secrets) > 0 {
			if p.SecretRef, err = r.Secrets.Put(parsed.Secrets); err != nil {
				return err
			}
			newRefs = append(newRefs, p.SecretRef)
		}
		return nil
	}
	now := r.now()
	for id, parsed := range update {
		i := indexOf(ps, id)
		if i < 0 || ps[i].SubscriptionID != subID {
			continue
		}
		old := ps[i].SecretRef
		if err := put(&ps[i], parsed); err != nil {
			undo()
			return err
		}
		ps[i].UpdatedAt = now
		if old != "" {
			oldRefs = append(oldRefs, old)
		}
	}
	for _, parsed := range add { // no policy: everything through the VPN (004 FR-004)
		p := Profile{ID: store.NewID(), Name: uniqueName(ps, parsed.Name), KillSwitch: true,
			SubscriptionID: subID, CreatedAt: now, UpdatedAt: now}
		if err := put(&p, parsed); err != nil {
			undo()
			return err
		}
		ps = append(ps, p)
	}
	ps = slices.DeleteFunc(ps, func(p Profile) bool {
		gone := p.SubscriptionID == subID && slices.Contains(remove, p.ID)
		if gone && p.SecretRef != "" {
			oldRefs = append(oldRefs, p.SecretRef)
		}
		return gone
	})
	for j := range ps { // a deleted backup is no backup
		if slices.Contains(remove, ps[j].FailoverProfileID) {
			ps[j].FailoverProfileID = ""
		}
	}
	if err := r.Store.Save(profilesDoc, profilesVersion, ps); err != nil {
		undo()
		return err
	}
	var errs []error
	for _, ref := range oldRefs {
		errs = append(errs, r.Secrets.Delete(ref))
	}
	return errors.Join(errs...)
}

// DetachSubscription turns the profiles of a deleted subscription into ordinary profiles.
func (r *Repo) DetachSubscription(subID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	ps, err := r.load()
	if err != nil {
		return err
	}
	for i := range ps {
		if ps[i].SubscriptionID == subID {
			ps[i].SubscriptionID = ""
		}
	}
	return r.Store.Save(profilesDoc, profilesVersion, ps)
}
