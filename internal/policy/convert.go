package policy

import (
	"slices"

	"splitway/internal/rules"
	"splitway/internal/store"
)

// policyV1 is a policy of schema version 1: a mode and one list per mode (features 001-003).
type policyV1 struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Mode            rules.Mode `json:"mode"`
	BlacklistListID string     `json:"blacklistListId"`
	WhitelistListID string     `json:"whitelistListId"`
}

// convertV1 turns version-1 policies and lists into the one-list shape (004 plan D6): a blacklist
// or whitelist policy keeps its ID, name and mode and owns its active list, renamed after it; a
// list an earlier policy already took is copied under a new ID; mode-off policies and lists no
// policy owns are dropped. A policy whose active list is missing is dropped too (a profile on
// it then has no policy).
func convertV1(ps []policyV1, ls []rules.List) ([]Policy, []rules.List) {
	outP := []Policy{}
	outL := []rules.List{}
	taken := map[string]bool{}
	for _, p := range ps {
		var lid string
		switch p.Mode {
		case rules.Blacklist:
			lid = p.BlacklistListID
		case rules.Whitelist:
			lid = p.WhitelistListID
		default:
			continue
		}
		i := slices.IndexFunc(ls, func(l rules.List) bool { return l.ID == lid })
		if i < 0 {
			continue
		}
		l := rules.List{ID: lid, Name: p.Name, Rules: slices.Clone(ls[i].Rules)}
		if l.Rules == nil {
			l.Rules = []rules.Rule{}
		}
		if taken[lid] {
			l.ID = store.NewID()
		}
		taken[lid] = true
		outL = append(outL, l)
		outP = append(outP, Policy{ID: p.ID, Name: p.Name, Mode: p.Mode, ListID: l.ID})
	}
	return outP, outL
}
