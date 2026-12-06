package profile

import (
	"encoding/json"
	"errors"
	"slices"

	"customvpnclient/internal/store"
)

// ApplySubscription stores a subscription refresh in one save (003 US11): update replaces the
// protocol, settings and secrets of existing profiles (name, policy, kill switch and backup
// stay), add creates profiles of the subscription, remove deletes profiles. Secrets are stored
// first and the replaced ones deleted after the save, so no saved profile points at a missing blob.
func (r *Repo) ApplySubscription(subID string, update map[string]Parsed, add []Parsed, remove []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	ps, err := r.load()
	if err != nil {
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
	if len(add) > 0 {
		policyID, err := r.DefaultPolicy()
		if err != nil {
			undo()
			return err
		}
		for _, parsed := range add {
			p := Profile{ID: store.NewID(), Name: uniqueName(ps, parsed.Name), PolicyID: policyID, KillSwitch: true,
				SubscriptionID: subID, CreatedAt: now, UpdatedAt: now}
			if err := put(&p, parsed); err != nil {
				undo()
				return err
			}
			ps = append(ps, p)
		}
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
