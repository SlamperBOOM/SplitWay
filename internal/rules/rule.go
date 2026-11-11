package rules

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Kind is a rule target kind (data-model.md).
type Kind string

// Rule kinds.
const (
	Domain         Kind = "domain"
	DomainWildcard Kind = "domainWildcard"
	IP             Kind = "ip"
	CIDR           Kind = "cidr"
	App            Kind = "app"
)

// Rule is one entry of a rule list. Value is normalized on save.
type Rule struct {
	Kind    Kind   `json:"kind"`
	Value   string `json:"value"`
	Comment string `json:"comment,omitempty"`
}

// Key identifies a rule for duplicate detection: equal keys are equal normalized rules.
// App paths compare case-insensitively, like Windows paths.
func (r Rule) Key() string {
	return string(r.Kind) + ":" + strings.ToLower(r.Value)
}

// Mode is a routing policy mode (FR-005).
type Mode string

// Policy modes.
const (
	Off       Mode = "off"
	Blacklist Mode = "blacklist"
	Whitelist Mode = "whitelist"
)

// Valid reports whether m is a known mode.
func (m Mode) Valid() bool { return m == Off || m == Blacklist || m == Whitelist }

// MaxRules is the largest list size (SC-005).
const MaxRules = 5000

// List is a named rule list.
type List struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Rules []Rule `json:"rules"`
}

// Validate checks list constraints: name 1-64 chars, 0-5,000 valid rules, no duplicates.
// Rules must already be normalized; Validate normalizes copies to compare.
func (l List) Validate() error {
	if n := utf8.RuneCountInString(strings.TrimSpace(l.Name)); n < 1 || n > 64 {
		return errors.New("rule list name must be 1-64 characters")
	}
	if len(l.Rules) > MaxRules {
		return fmt.Errorf("rule list has %d rules; the limit is %d", len(l.Rules), MaxRules)
	}
	seen := make(map[string]bool, len(l.Rules))
	for i, r := range l.Rules {
		n, err := Normalize(r)
		if err != nil {
			return fmt.Errorf("rule %d: %w", i+1, err)
		}
		if seen[n.Key()] {
			return fmt.Errorf("rule %d: duplicate of an earlier rule (%s %s)", i+1, n.Kind, n.Value)
		}
		seen[n.Key()] = true
	}
	return nil
}

// NormalizeAll normalizes every rule and drops duplicates, keeping the first occurrence.
func NormalizeAll(rs []Rule) ([]Rule, error) {
	out := make([]Rule, 0, len(rs))
	seen := make(map[string]bool, len(rs))
	for i, r := range rs {
		n, err := Normalize(r)
		if err != nil {
			return nil, fmt.Errorf("rule %d: %w", i+1, err)
		}
		if !seen[n.Key()] {
			seen[n.Key()] = true
			out = append(out, n)
		}
	}
	return out, nil
}
