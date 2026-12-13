package backup

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"splitway/internal/policy"
	"splitway/internal/profile"
	"splitway/internal/rules"
	"splitway/internal/store"
)

// ProfileEntry is one profile with its secrets; SecretRef is dropped (it names a local blob).
type ProfileEntry struct {
	Profile profile.Profile   `json:"profile"`
	Secrets map[string]string `json:"secrets,omitempty"`
}

// Payload is the plaintext of a backup (contracts/backup-format.md).
type Payload struct {
	CreatedAt     time.Time       `json:"createdAt"`
	ClientVersion string          `json:"clientVersion"`
	Profiles      []ProfileEntry  `json:"profiles"`
	Policies      []policy.Policy `json:"policies"`
	Lists         []rules.List    `json:"lists"`
	Settings      store.Settings  `json:"settings"`
}

// Mode is how an import treats what is already stored.
type Mode string

// Import modes.
const (
	Merge   Mode = "merge"
	Replace Mode = "replace"
)

// Counts are the items an import stored.
type Counts struct {
	Profiles int `json:"profiles"`
	Policies int `json:"policies"`
	Lists    int `json:"lists"`
}

// Repos are the stores a backup reads and restores.
type Repos struct {
	Profiles *profile.Repo
	Policies *policy.Repo
	Secrets  *store.Secrets
	Settings *store.SettingsRepo
}

// Collect reads everything a backup holds, secrets included.
func (r Repos) Collect(clientVersion string) (Payload, error) {
	ps, err := r.Profiles.List()
	if err != nil {
		return Payload{}, err
	}
	pols, err := r.Policies.ListPolicies()
	if err != nil {
		return Payload{}, err
	}
	ls, err := r.Policies.Lists()
	if err != nil {
		return Payload{}, err
	}
	set, err := r.Settings.Get()
	if err != nil {
		return Payload{}, err
	}
	out := Payload{CreatedAt: time.Now().UTC(), ClientVersion: clientVersion, Policies: pols, Lists: ls, Settings: set}
	for _, p := range ps {
		e := ProfileEntry{Profile: p}
		if p.SecretRef != "" {
			if e.Secrets, err = r.Secrets.Get(p.SecretRef); err != nil {
				return Payload{}, fmt.Errorf("reading the secrets of %s: %w", p.Name, err)
			}
		}
		e.Profile.SecretRef = ""
		out.Profiles = append(out.Profiles, e)
	}
	return out, nil
}

// Restore stores the backup's items (FR-020): the whole new state is built and validated
// first, so an invalid item changes nothing. Merge gives every item a new id and renames
// clashing profiles and policies; replace removes what is stored and keeps the backup's ids.
// Disconnecting before a replace is the caller's job.
func (r Repos) Restore(in Payload, mode Mode) (Counts, error) {
	if mode != Merge && mode != Replace {
		return Counts{}, fmt.Errorf("unknown import mode %q", mode)
	}
	var curPs []profile.Profile
	var curPols []policy.Policy
	var curLs []rules.List
	if mode == Merge {
		var err error
		if curPs, err = r.Profiles.List(); err != nil {
			return Counts{}, err
		}
		if curPols, err = r.Policies.ListPolicies(); err != nil {
			return Counts{}, err
		}
		if curLs, err = r.Policies.Lists(); err != nil {
			return Counts{}, err
		}
	}
	id := func(old string) string { return old }
	if mode == Merge {
		ids := map[string]string{}
		id = func(old string) string {
			if _, ok := ids[old]; !ok {
				ids[old] = store.NewID()
			}
			return ids[old]
		}
	}

	ls := curLs
	inLists := map[string]bool{}
	for _, l := range in.Lists {
		if err := l.Validate(); err != nil {
			return Counts{}, &policy.InvalidError{Msg: fmt.Sprintf("rule list %q: %v", l.Name, err), Rule: true}
		}
		inLists[l.ID] = true
		l.ID = id(l.ID)
		ls = append(ls, l)
	}
	pols := curPols
	inPols := map[string]bool{}
	for _, p := range in.Policies {
		if err := p.Validate(); err != nil {
			return Counts{}, &policy.InvalidError{Msg: fmt.Sprintf("policy %q: %v", p.Name, err)}
		}
		if !inLists[p.ListID] {
			return Counts{}, &policy.InvalidError{Msg: fmt.Sprintf("policy %q names a rule list the backup does not hold", p.Name)}
		}
		inPols[p.ID] = true
		p.ID, p.ListID = id(p.ID), id(p.ListID)
		p.Name = unique(p.Name, func(n string) bool {
			for _, q := range pols {
				if strings.EqualFold(q.Name, n) {
					return true
				}
			}
			return false
		})
		if i := slices.IndexFunc(ls, func(l rules.List) bool { return l.ID == p.ListID }); i >= 0 {
			ls[i].Name = p.Name // the list's name follows its policy (004)
		}
		pols = append(pols, p)
	}
	inProfiles := map[string]bool{}
	for _, e := range in.Profiles {
		inProfiles[e.Profile.ID] = true
	}
	ps := curPs
	var secrets []map[string]string // per new profile, in order
	for _, e := range in.Profiles {
		p := e.Profile
		if err := profile.Validate(p, e.Secrets); err != nil {
			return Counts{}, err
		}
		if p.PolicyID != "" && !inPols[p.PolicyID] {
			return Counts{}, &policy.InvalidError{Msg: fmt.Sprintf("profile %q names a policy the backup does not hold", p.Name)}
		}
		// Subscriptions are not in a backup: their profiles come back as ordinary ones.
		p.ID, p.SecretRef, p.SubscriptionID = id(p.ID), "", ""
		if p.PolicyID != "" { // empty: no policy (004 FR-003)
			p.PolicyID = id(p.PolicyID)
		}
		if p.FailoverProfileID != "" {
			if inProfiles[p.FailoverProfileID] {
				p.FailoverProfileID = id(p.FailoverProfileID)
			} else {
				p.FailoverProfileID = ""
			}
		}
		p.Name = unique(p.Name, func(n string) bool {
			for _, q := range ps {
				if strings.EqualFold(q.Name, n) {
					return true
				}
			}
			return false
		})
		ps = append(ps, p)
		secrets = append(secrets, e.Secrets)
	}

	// Valid: store. Secrets first, so no saved profile points at a missing blob.
	var oldRefs []string
	if mode == Replace {
		old, err := r.Profiles.List()
		if err != nil {
			return Counts{}, err
		}
		for _, p := range old {
			if p.SecretRef != "" {
				oldRefs = append(oldRefs, p.SecretRef)
			}
		}
	}
	var newRefs []string
	undo := func() {
		for _, ref := range newRefs {
			_ = r.Secrets.Delete(ref)
		}
	}
	first := len(curPs)
	for i, s := range secrets {
		if len(s) == 0 {
			continue
		}
		ref, err := r.Secrets.Put(s)
		if err != nil {
			undo()
			return Counts{}, err
		}
		newRefs = append(newRefs, ref)
		ps[first+i].SecretRef = ref
	}
	if err := r.Policies.ReplaceAll(pols, ls); err != nil {
		undo()
		return Counts{}, err
	}
	if err := r.Profiles.ReplaceAll(ps); err != nil {
		undo()
		return Counts{}, err
	}
	var errs []error
	for _, ref := range oldRefs {
		errs = append(errs, r.Secrets.Delete(ref))
	}
	if mode == Replace {
		// Settings that belong to this computer stay: start with Windows (a registry entry),
		// keep running (the service start type) and local update preferences.
		_, err := r.Settings.Update(func(s *store.Settings) error {
			b := in.Settings
			b.StartWithWindows, b.KeepRunning = s.StartWithWindows, s.KeepRunning
			b.UpdateCheck, b.PresetUpdates = s.UpdateCheck, s.PresetUpdates
			b.LastUpdateCheck, b.SkippedVersion = s.LastUpdateCheck, s.SkippedVersion
			b.LastProfileID = id(b.LastProfileID)
			if b.Language == "" {
				b.Language = s.Language
			}
			*s = b
			return nil
		})
		errs = append(errs, err)
	}
	return Counts{Profiles: len(in.Profiles), Policies: len(in.Policies), Lists: len(in.Lists)}, errors.Join(errs...)
}

// unique appends " (2)", " (3)", ... to name until taken reports false, within 64 characters.
func unique(name string, taken func(string) bool) string {
	n := name
	for i := 2; taken(n); i++ {
		suffix := fmt.Sprintf(" (%d)", i)
		r := []rune(name)
		if len(r)+utf8.RuneCountInString(suffix) > 64 {
			r = r[:64-utf8.RuneCountInString(suffix)]
		}
		n = string(r) + suffix
	}
	return n
}
