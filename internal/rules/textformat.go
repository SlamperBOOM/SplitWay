package rules

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// LineError identifies a rejected rule by its line and, in a comma list, entry.
type LineError struct {
	Line    int    `json:"line"`
	Entry   int    `json:"entry,omitempty"`
	Message string `json:"message"`
}

// ImportResult summarizes a text import (contracts/rules-text-format.md).
type ImportResult struct {
	Added   int         `json:"added"`
	Skipped int         `json:"skipped"`
	Errors  []LineError `json:"errors"`
}

// ParseLine parses one non-blank, non-comment line of the text format.
func ParseLine(line string) (Rule, error) {
	var r Rule
	if rest, ok := strings.CutPrefix(line, "app:"); ok {
		// The path may contain spaces; it runs to an optional " #" comment.
		path, comment, _ := strings.Cut(rest, " #")
		r = Rule{Kind: App, Value: strings.TrimSpace(path), Comment: strings.TrimSpace(comment)}
	} else {
		value, tail, _ := strings.Cut(line, " ")
		if i := strings.IndexAny(value, "\t"); i >= 0 {
			value, tail = value[:i], value[i:]+" "+tail
		}
		tail = strings.TrimSpace(tail)
		if tail != "" {
			c, ok := strings.CutPrefix(tail, "#")
			if !ok {
				return r, fmt.Errorf("unexpected text after rule: %q (comments start with #)", tail)
			}
			r.Comment = strings.TrimSpace(c)
		}
		r.Value, r.Kind = value, detectKind(value)
	}
	return Normalize(r)
}

func detectKind(v string) Kind {
	switch {
	case strings.HasPrefix(v, "*"):
		return DomainWildcard
	case strings.Contains(v, "/"):
		return CIDR
	}
	if _, err := netip.ParseAddr(v); err == nil {
		return IP
	}
	return Domain
}

// ImportText parses content and adds its rules to existing (replace=false) or replaces the
// list. Invalid lines never abort the import; duplicates after normalization are skipped.
// existing is not modified.
func ImportText(existing []Rule, content string, replace bool) ([]Rule, ImportResult) {
	var out []Rule
	if !replace {
		out = slices.Clone(existing)
	}
	seen := make(map[string]bool, len(out))
	for _, r := range out {
		seen[r.Key()] = true
	}
	own := OwnRules(out)
	res := ImportResult{Errors: []LineError{}}
	add := func(text string, line, entry int, comment string) {
		r, err := ParseLine(text)
		if err == nil && entry != 0 {
			if r.Kind != Domain && r.Kind != DomainWildcard {
				err = fmt.Errorf("comma-separated entries must be domains or wildcard domains")
			}
			r.Comment = comment
		}
		switch {
		case err != nil:
			res.Errors = append(res.Errors, LineError{Line: line, Entry: entry, Message: err.Error()})
		case seen[r.Key()]:
			res.Skipped++
		case own >= MaxRules || len(out) >= MaxListRules:
			res.Errors = append(res.Errors, LineError{Line: line, Entry: entry, Message: fmt.Sprintf("list is full (%d rules of your own)", MaxRules)})
		default:
			seen[r.Key()] = true
			out = append(out, r)
			own++
			res.Added++
		}
	}
	for i, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		values, comment, commaRow := splitDomainRow(line)
		if !commaRow {
			add(line, i+1, 0, "")
			continue
		}
		if err := validateComment(comment); err != nil {
			res.Errors = append(res.Errors, LineError{Line: i + 1, Message: err.Error()})
			continue
		}
		entry := 0
		for value := range strings.SplitSeq(values, ",") {
			entry++
			if value = strings.TrimSpace(value); value != "" {
				add(value, i+1, entry, comment)
			}
		}
	}
	return out, res
}

// splitDomainRow leaves single rules and application paths to the legacy parser.
func splitDomainRow(line string) (string, string, bool) {
	if strings.HasPrefix(line, "app:") {
		return "", "", false
	}
	var comment string
	for i := 1; i < len(line); i++ {
		if line[i] == '#' && (line[i-1] == ' ' || line[i-1] == '\t') {
			line, comment = line[:i], strings.TrimSpace(line[i+1:])
			break
		}
	}
	return line, comment, strings.Contains(line, ",")
}

var exportOrder = map[Kind]int{App: 0, IP: 1, Domain: 2, DomainWildcard: 3, CIDR: 4}

// ExportText writes rules grouped by kind in precedence order, each group sorted, comments
// preserved. ImportText(nil, ExportText(l)) yields l in export order. Preset rules are exported
// like the user's own: the text format has no place for their source, so imported back they
// become own rules (documented in the user guide).
func ExportText(rs []Rule) string {
	sorted := slices.Clone(rs)
	slices.SortStableFunc(sorted, func(a, b Rule) int {
		if c := cmp.Compare(exportOrder[a.Kind], exportOrder[b.Kind]); c != 0 {
			return c
		}
		switch a.Kind {
		case IP:
			x, _ := netip.ParseAddr(a.Value)
			y, _ := netip.ParseAddr(b.Value)
			return x.Compare(y)
		case CIDR:
			x, _ := netip.ParsePrefix(a.Value)
			y, _ := netip.ParsePrefix(b.Value)
			if c := x.Addr().Compare(y.Addr()); c != 0 {
				return c
			}
			return cmp.Compare(x.Bits(), y.Bits())
		}
		return cmp.Compare(strings.ToLower(a.Value), strings.ToLower(b.Value))
	})
	var b strings.Builder
	for _, r := range sorted {
		if r.Kind == App {
			b.WriteString("app:")
		}
		b.WriteString(r.Value)
		if r.Comment != "" {
			b.WriteString(" # ")
			b.WriteString(r.Comment)
		}
		b.WriteByte('\n')
	}
	return b.String()
}
