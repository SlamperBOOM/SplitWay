package policy

import (
	"errors"
	"strings"
	"unicode/utf8"

	"customvpnclient/internal/rules"
)

// Policy is a routing policy (data-model.md). Each mode keeps its own list, so switching mode
// never loses rules (FR-010).
type Policy struct {
	ID                string     `json:"id"`
	Name              string     `json:"name"`
	Mode              rules.Mode `json:"mode"`
	BlacklistListID   string     `json:"blacklistListId"`
	WhitelistListID   string     `json:"whitelistListId"`
	AllowLocalNetwork bool       `json:"allowLocalNetwork"`
}

// New returns a policy with the defaults: mode off, local network allowed (FR-021).
func New(id, name, blacklistListID, whitelistListID string) Policy {
	return Policy{ID: id, Name: name, Mode: rules.Off, BlacklistListID: blacklistListID,
		WhitelistListID: whitelistListID, AllowLocalNetwork: true}
}

// Validate checks the data-model constraints.
func (p Policy) Validate() error {
	if n := utf8.RuneCountInString(strings.TrimSpace(p.Name)); n < 1 || n > 64 {
		return errors.New("policy name must be 1-64 characters")
	}
	if !p.Mode.Valid() {
		return errors.New(`policy mode must be "off", "blacklist", or "whitelist"`)
	}
	if p.BlacklistListID == "" || p.WhitelistListID == "" {
		return errors.New("policy needs both a blacklist and a whitelist rule list")
	}
	if p.BlacklistListID == p.WhitelistListID {
		return errors.New("blacklist and whitelist must be different rule lists")
	}
	return nil
}

// ActiveListID returns the list used by the current mode, or "" in mode off.
func (p Policy) ActiveListID() string {
	switch p.Mode {
	case rules.Blacklist:
		return p.BlacklistListID
	case rules.Whitelist:
		return p.WhitelistListID
	}
	return ""
}
