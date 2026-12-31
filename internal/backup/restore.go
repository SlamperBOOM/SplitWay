package backup

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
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

// snapshot holds the repositories in a fixed order through the final read or
// pointer switch. Their public operations acquire their own mutexes, so the
// private views below share the Store, never the outer locks.
func (r Repos) snapshot() (Repos, func()) {
	profiles := r.Profiles.LockForBackup()
	policies := r.Policies.LockForBackup()
	settings := r.Settings.LockForBackup()
	view := Repos{
		Profiles: &profile.Repo{Store: r.Profiles.Store, Secrets: r.Secrets},
		Policies: &policy.Repo{Store: r.Policies.Store, Log: r.Policies.Log},
		Settings: &store.SettingsRepo{Store: r.Settings.Store},
		Secrets:  r.Secrets,
	}
	return view, func() { settings(); policies(); profiles() }
}

// Collect reads everything a backup holds, secrets included.
func (r Repos) Collect(clientVersion string) (Payload, error) {
	r, release := r.snapshot()
	defer release()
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
	// Download consent and release check timing belong to this installation.
	set.AutoDownload = false
	set.LastUpdateCheck, set.LastUpdateSuccess = "", ""
	set.UpdateFailureCount, set.UpdateRetryAfter = 0, ""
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
// first, so an invalid item changes nothing. Merge reuses identical entries and renames
// clashing profiles and policies; replace removes what is stored and keeps the backup's ids.
// Disconnecting before a replace is the caller's job.
func (r Repos) Restore(in Payload, mode Mode) (Counts, error) {
	if mode != Merge && mode != Replace {
		return Counts{}, fmt.Errorf("unknown import mode %q", mode)
	}
	r, release := r.snapshot()
	defer release()
	old, err := r.Profiles.List()
	if err != nil {
		return Counts{}, err
	}
	settings, err := r.Settings.Get()
	if err != nil {
		return Counts{}, err
	}
	var curPs []profile.Profile
	var curPols []policy.Policy
	var curLs []rules.List
	if mode == Merge {
		curPs = old
		for i := range curPs {
			var values map[string]string
			if ref := curPs[i].SecretRef; ref != "" {
				if values, err = r.Secrets.Get(ref); err != nil {
					return Counts{}, err
				}
			}
			if err := profile.Normalize(&curPs[i], values); err != nil {
				return Counts{}, err
			}
		}
		if curPols, err = r.Policies.ListPolicies(); err != nil {
			return Counts{}, err
		}
		if curLs, err = r.Policies.Lists(); err != nil {
			return Counts{}, err
		}
	}
	matched := map[string]string{}
	if mode == Merge {
		if err := r.matchExisting(in, curPs, curPols, curLs, matched); err != nil {
			return Counts{}, err
		}
	}
	id := func(old string) string { return old }
	if mode == Merge {
		ids := maps.Clone(matched)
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
		if l.ID == "" {
			return Counts{}, &policy.InvalidError{Msg: "missing list id", Rule: true}
		}
		l.Rules, err = rules.NormalizeAll(l.Rules)
		if err != nil {
			return Counts{}, &policy.InvalidError{Msg: err.Error(), Rule: true}
		}
		inLists[l.ID] = true
		if matched[l.ID] != "" {
			continue
		}
		l.ID = id(l.ID)
		l.Version = store.NewID() // an editor opened before replace must reload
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
		if p.ID == "" {
			return Counts{}, &policy.InvalidError{Msg: "missing policy id"}
		}
		inPols[p.ID] = true
		if matched[p.ID] != "" {
			continue
		}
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
		if e.Profile.ID == "" {
			return Counts{}, &profile.InvalidError{Msg: "missing profile id"}
		}
		inProfiles[e.Profile.ID] = true
	}
	ps := curPs
	added := make(map[string]map[string]string)
	for _, e := range in.Profiles {
		p := e.Profile
		if err := profile.Normalize(&p, e.Secrets); err != nil {
			return Counts{}, err
		}
		if p.PolicyID != "" && !inPols[p.PolicyID] {
			return Counts{}, &policy.InvalidError{Msg: fmt.Sprintf("profile %q names a policy the backup does not hold", p.Name)}
		}
		if matched[p.ID] != "" {
			continue
		}
		// Subscriptions are not in a backup: their profiles come back as ordinary ones.
		p.ID, p.SecretRef, p.SubscriptionID = id(p.ID), "", ""
		if p.PolicyID != "" { // empty: no policy (004 FR-003)
			p.PolicyID = id(p.PolicyID)
		}
		if p.FailoverProfileID != "" {
			if !inProfiles[p.FailoverProfileID] {
				return Counts{}, &profile.InvalidError{Msg: "backup profile is missing"}
			}
			p.FailoverProfileID = id(p.FailoverProfileID)
		}
		p.Name = unique(p.Name, func(n string) bool {
			for _, q := range ps {
				if strings.EqualFold(q.Name, n) {
					return true
				}
			}
			return false
		})
		if len(e.Secrets) > 0 {
			p.SecretRef = store.NewID()
			added[p.SecretRef] = e.Secrets
		}
		ps = append(ps, p)
	}

	if mode == Replace {
		settings = settings.RestoredSettings(in.Settings, inProfiles)
	}
	if err := settings.Validate(); err != nil {
		return Counts{}, &policy.InvalidError{Msg: fmt.Sprintf("invalid backup settings: %v", err)}
	}
	if err := validateLinks(ps, pols, ls); err != nil {
		return Counts{}, err
	}

	// Ignore SecretRef in the archive. Retire only old profile blobs that the
	// final snapshot no longer needs, never a subscription URL or a merged key.
	keep := make(map[string]bool)
	for _, p := range ps {
		keep[p.SecretRef] = true
	}
	var retired []string
	for _, p := range old {
		if p.SecretRef != "" && !keep[p.SecretRef] {
			retired = append(retired, p.SecretRef)
		}
	}
	err = r.Profiles.Store.PublishRestore(r.Secrets, added, retired, func(stage *store.Store) error {
		if err := (&policy.Repo{Store: stage}).ReplaceAll(pols, ls); err != nil {
			return err
		}
		if err := (&profile.Repo{Store: stage}).ReplaceAll(ps); err != nil {
			return err
		}
		_, err := (&store.SettingsRepo{Store: stage}).Update(func(s *store.Settings) error {
			*s = settings
			return nil
		})
		return err
	})
	if err != nil {
		return Counts{}, err
	}
	return Counts{Profiles: len(ps) - len(curPs), Policies: len(pols) - len(curPols), Lists: len(ls) - len(curLs)}, nil
}

// validateLinks checks the merged graph, including local IDs retained by merge.
// Every policy owns one distinct list. A failover must name a different profile.
func validateLinks(ps []profile.Profile, pols []policy.Policy, ls []rules.List) error {
	lists := make(map[string]bool)
	for _, l := range ls {
		if l.ID == "" || lists[l.ID] {
			return &policy.InvalidError{Msg: "missing or duplicate list id", Rule: true}
		}
		lists[l.ID] = true
	}
	policies := make(map[string]bool)
	for _, p := range pols {
		if p.ID == "" || policies[p.ID] || !lists[p.ListID] {
			return &policy.InvalidError{Msg: "duplicate policy or invalid list reference"}
		}
		policies[p.ID] = true
		delete(lists, p.ListID)
	}
	if len(lists) != 0 {
		return &policy.InvalidError{Msg: "rule list has no policy"}
	}
	profiles := make(map[string]bool)
	for _, p := range ps {
		if p.ID == "" || profiles[p.ID] || p.PolicyID != "" && !policies[p.PolicyID] {
			return &profile.InvalidError{Msg: "duplicate profile or invalid policy reference"}
		}
		profiles[p.ID] = true
	}
	for _, p := range ps {
		if id := p.FailoverProfileID; id != "" && (id == p.ID || !profiles[id]) {
			return &profile.InvalidError{Msg: "invalid backup profile reference"}
		}
	}
	return nil
}

// unique appends a copy suffix to name until taken reports false, within 64 characters.
func unique(name string, taken func(string) bool) string {
	n := name
	for i := 2; taken(n); i++ {
		suffix := " (из копии)"
		if i > 2 {
			suffix += fmt.Sprintf(" (%d)", i-1)
		}
		r := []rune(name)
		if len(r)+utf8.RuneCountInString(suffix) > 64 {
			r = r[:64-utf8.RuneCountInString(suffix)]
		}
		n = string(r) + suffix
	}
	return n
}

// Match policies together with their owned list, then resolve failover links before
// comparing profiles. Neither a matching name nor a reused ID proves equality.
func (r Repos) matchExisting(in Payload, ps []profile.Profile, pols []policy.Policy, ls []rules.List, matched map[string]string) error {
	incoming := make([]profile.Profile, len(in.Profiles))
	for i, e := range in.Profiles {
		incoming[i] = e.Profile
	}
	if err := validateLinks(incoming, in.Policies, in.Lists); err != nil {
		return err
	}
	lookup := func(lists []rules.List) map[string][]rules.Rule {
		out := map[string][]rules.Rule{}
		for _, l := range lists {
			out[l.ID] = l.Rules
		}
		return out
	}
	src, dst := lookup(in.Lists), lookup(ls)
	for _, p := range in.Policies {
		for _, q := range pols {
			if p.Name == q.Name && p.Mode == q.Mode && reflect.DeepEqual(src[p.ListID], dst[q.ListID]) {
				matched[p.ID] = q.ID
				matched[p.ListID] = q.ListID
				break
			}
		}
	}
	canonical := func(p profile.Profile) string {
		p.ID = ""
		p.SecretRef = ""
		p.CreatedAt = time.Time{}
		p.UpdatedAt = time.Time{}
		b, _ := json.Marshal(p)
		return string(b)
	}
	local := map[string]profile.Profile{}
	for _, p := range ps {
		local[canonical(p)] = p
	}
	for progress := true; progress; {
		progress = false
		for _, e := range in.Profiles {
			p := e.Profile
			if matched[p.ID] != "" || p.PolicyID != "" && matched[p.PolicyID] == "" || p.FailoverProfileID != "" && matched[p.FailoverProfileID] == "" {
				continue
			}
			if err := profile.Normalize(&p, e.Secrets); err != nil {
				return err
			}
			p.PolicyID = matched[p.PolicyID]
			p.FailoverProfileID = matched[p.FailoverProfileID]
			p.SubscriptionID = ""
			q, ok := local[canonical(p)]
			if !ok {
				continue
			}
			var sec map[string]string
			if q.SecretRef != "" {
				var err error
				sec, err = r.Secrets.Get(q.SecretRef)
				if err != nil {
					return err
				}
			}
			if maps.Equal(sec, e.Secrets) {
				matched[p.ID] = q.ID
				progress = true
			}
		}
	}
	return nil
}
