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
	// Source is the id of the preset that added the rule; empty for the user's own rules (US5).
	Source string `json:"source,omitempty"`
}

// Key identifies a rule for duplicate detection: equal keys are equal normalized rules.
// Windows app paths compare case-insensitively. Source is not part of it.
func (r Rule) Key() string {
	if r.Kind == App && IsUnixApp(r.Value) {
		return string(r.Kind) + ":" + r.Value
	}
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

// MaxRules is the most of the user's own rules a list may hold (SC-005).
const MaxRules = 5000

// MaxListRules caps a whole list, preset rules included (feature 003 plan D5): the ru-ip preset
// alone has about 8,700 ranges. Measured in T052: 20,000 rules build a plan in 3 ms, write their
// rule-set in 6 ms, and sing-box loads it in under 0.4 s.
const MaxListRules = 20000

// List is a named rule list.
type List struct {
	// Version is the revision read by the caller. Old documents start at "".
	Version string `json:"version,omitempty"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Rules   []Rule `json:"rules"`
}

// Validate checks list constraints: name 1-64 chars, at most MaxRules own rules and
// MaxListRules in all, every rule valid, no duplicates. Validate normalizes copies to compare.
func (l List) Validate() error {
	if n := utf8.RuneCountInString(strings.TrimSpace(l.Name)); n < 1 || n > 64 {
		return errors.New("rule list name must be 1-64 characters")
	}
	if own := OwnRules(l.Rules); own > MaxRules {
		return fmt.Errorf("rule list has %d rules of your own; the limit is %d", own, MaxRules)
	}
	if len(l.Rules) > MaxListRules {
		return fmt.Errorf("rule list has %d rules with presets; the limit is %d", len(l.Rules), MaxListRules)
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

// OwnRules counts the rules no preset added.
func OwnRules(rs []Rule) int {
	n := 0
	for _, r := range rs {
		if r.Source == "" {
			n++
		}
	}
	return n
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
