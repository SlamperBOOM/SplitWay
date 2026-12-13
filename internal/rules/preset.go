package rules

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// presetID is the form of a preset id: also its file name in rules/presets.
var presetID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// Preset is a ready-made rule list shipped with the client (US5, FR-009): a text file in the
// rule format whose header lines name it.
type Preset struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	NameRU        string `json:"nameRu,omitempty"`
	Description   string `json:"description"`
	DescriptionRU string `json:"descriptionRu,omitempty"`
	Mode          Mode   `json:"mode"`    // the mode the preset is meant for
	Version       string `json:"version"` // positive integer, or a legacy YYYY-MM-DD date
	Source        string `json:"source"`  // where the list comes from
	Rules         []Rule `json:"-"`
}

// ParsePreset reads a preset file. Header lines "# key: value" come first (id, name, mode,
// version and source required; description, name-ru, description-ru optional); then rule lines,
// blank lines and comments as in the rule text format. Any invalid rule line rejects the whole
// preset, with its line number. Rules get Source = id; duplicates are dropped.
func ParsePreset(content string) (Preset, error) {
	var p Preset
	fields := map[string]*string{
		"id": &p.ID, "name": &p.Name, "name-ru": &p.NameRU, "description": &p.Description,
		"description-ru": &p.DescriptionRU, "version": &p.Version, "source": &p.Source,
	}
	var mode string
	fields["mode"] = &mode
	seen := map[string]bool{}
	header := true
	for i, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if strings.HasPrefix(line, "#") {
			if k, v, ok := strings.Cut(strings.TrimSpace(line[1:]), ":"); ok && header {
				if f, known := fields[strings.TrimSpace(k)]; known {
					*f = strings.TrimSpace(v)
				}
			}
			continue
		}
		if line == "" {
			continue
		}
		header = false
		r, err := ParseLine(line)
		if err != nil {
			return Preset{}, fmt.Errorf("line %d: %w", i+1, err)
		}
		if !seen[r.Key()] {
			seen[r.Key()] = true
			p.Rules = append(p.Rules, r)
		}
	}
	p.Mode = Mode(mode)
	switch {
	case !presetID.MatchString(p.ID):
		return Preset{}, fmt.Errorf("header id: %q is not a preset id (a-z, 0-9, -)", p.ID)
	case p.Name == "":
		return Preset{}, errors.New("header name is missing")
	case p.Mode != Blacklist && p.Mode != Whitelist:
		return Preset{}, fmt.Errorf("header mode: %q, want blacklist or whitelist", mode)
	case p.Source == "":
		return Preset{}, errors.New("header source is missing")
	}
	if _, numeric := PresetVersionNumber(p.Version); !numeric {
		if date, err := time.Parse(time.DateOnly, p.Version); err != nil || date.Format(time.DateOnly) != p.Version {
			return Preset{}, fmt.Errorf("header version: %q, want a positive integer or YYYY-MM-DD", p.Version)
		}
	}
	if len(p.Rules) > MaxListRules {
		return Preset{}, fmt.Errorf("preset has %d rules; the limit is %d", len(p.Rules), MaxListRules)
	}
	for i := range p.Rules {
		p.Rules[i].Source = p.ID
	}
	return p, nil
}

// ApplyResult tells what applying a preset changed.
type ApplyResult struct {
	Added   int `json:"added"`
	Skipped int `json:"skipped"` // already in the list as a user rule or another preset's rule
	Removed int `json:"removed"` // rules of the preset's earlier application that it no longer has
}

// ApplyPreset replaces the rules p added before with p's rules, keeping every other rule; a rule
// already in the list is skipped, so a user rule always wins (FR-010). l is not modified. Over
// MaxListRules nothing is applied.
func ApplyPreset(l List, p Preset) (List, ApplyResult, error) {
	var res ApplyResult
	kept := make([]Rule, 0, len(l.Rules)+len(p.Rules))
	seen := make(map[string]bool, cap(kept))
	for _, r := range l.Rules {
		if r.Source == p.ID {
			continue
		}
		kept = append(kept, r)
		seen[r.Key()] = true
	}
	before := map[string]bool{}
	for _, r := range l.Rules {
		if r.Source == p.ID {
			before[r.Key()] = true
		}
	}
	for _, r := range p.Rules {
		switch {
		case seen[r.Key()]:
			res.Skipped++
		default:
			seen[r.Key()] = true
			r.Source = p.ID
			kept = append(kept, r)
			if !before[r.Key()] {
				res.Added++
			}
			delete(before, r.Key())
		}
	}
	res.Removed = len(before)
	if len(kept) > MaxListRules {
		return l, ApplyResult{}, fmt.Errorf("the list would have %d rules; the limit with presets is %d", len(kept), MaxListRules)
	}
	l.Rules = kept
	return l, res, nil
}

// RemovePreset drops the rules preset id added. l is not modified.
func RemovePreset(l List, id string) List {
	out := make([]Rule, 0, len(l.Rules))
	for _, r := range l.Rules {
		if r.Source != id {
			out = append(out, r)
		}
	}
	l.Rules = out
	return l
}

// ValidPresetID reports whether an ID can name a preset file.
func ValidPresetID(id string) bool { return presetID.MatchString(id) }

// PresetVersionNumber parses a publication number in canonical decimal form.
func PresetVersionNumber(s string) (uint64, bool) {
	if len(s) == 0 || s[0] < '1' || s[0] > '9' {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, 64)
	return n, err == nil
}

// ComparePresetVersions orders validated versions, with every legacy date before number 1.
func ComparePresetVersions(a, b string) int {
	x, xOK := PresetVersionNumber(a)
	y, yOK := PresetVersionNumber(b)
	if !xOK && !yOK {
		return strings.Compare(a, b)
	}
	return cmp.Compare(x, y)
}
