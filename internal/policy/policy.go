package policy

import (
	"errors"
	"strings"
	"unicode/utf8"

	"splitway/internal/rules"
)

// Policy is a routing policy: one type (blacklist or whitelist) and the one rule list it owns
// (004 FR-001, FR-002). Several profiles may use it.
type Policy struct {
	ID     string     `json:"id"`
	Name   string     `json:"name"`
	Mode   rules.Mode `json:"mode"`
	ListID string     `json:"listId"`
}

// None is "no policy": everything goes through the VPN except the local network (004 FR-003).
var None = Policy{Mode: rules.Off}

// Validate checks the data-model constraints.
func (p Policy) Validate() error {
	if n := utf8.RuneCountInString(strings.TrimSpace(p.Name)); n < 1 || n > 64 {
		return errors.New("policy name must be 1-64 characters")
	}
	if p.Mode != rules.Blacklist && p.Mode != rules.Whitelist {
		return errors.New(`policy mode must be "blacklist" or "whitelist"`)
	}
	if p.ListID == "" {
		return errors.New("policy needs a rule list")
	}
	return nil
}

// ActiveListID returns the policy's list, or "" for None.
func (p Policy) ActiveListID() string { return p.ListID }
