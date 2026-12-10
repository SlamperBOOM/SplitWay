package policy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"splitway/internal/rules"
)

const (
	shareFormat  = "splitway-policy"
	shareVersion = 1
	// MaxShareBytes bounds JSON policy files independently of the IPC envelope.
	MaxShareBytes = 4 << 20
)

// ShareExport holds a portable policy document and the number of skipped app rules.
type ShareExport struct {
	Document    json.RawMessage `json:"document"`
	OmittedApps int             `json:"omittedApps"`
}

type shareDocument struct {
	Format  string       `json:"format"`
	Version int          `json:"version"`
	Name    string       `json:"name"`
	Mode    rules.Mode   `json:"mode"`
	Rules   []rules.Rule `json:"rules"`
}

func encodeShare(p Policy, list rules.List) (ShareExport, error) {
	doc := shareDocument{Format: shareFormat, Version: shareVersion, Name: p.Name, Mode: p.Mode, Rules: make([]rules.Rule, 0, len(list.Rules))}
	out := ShareExport{}
	for _, rule := range list.Rules {
		if rule.Kind == rules.App {
			out.OmittedApps++
			continue
		}
		doc.Rules = append(doc.Rules, rule)
	}
	if err := doc.validate(); err != nil {
		return ShareExport{}, err
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return ShareExport{}, err
	}
	if len(b) > MaxShareBytes {
		return ShareExport{}, &InvalidError{Msg: "policy file exceeds 4 MiB"}
	}
	out.Document = b
	return out, nil
}

func decodeShare(data []byte) (shareDocument, error) {
	var doc shareDocument
	if len(data) > MaxShareBytes {
		return doc, &InvalidError{Msg: "policy file exceeds 4 MiB"}
	}
	if !utf8.Valid(data) {
		return doc, &InvalidError{Msg: "policy file must be UTF-8"}
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&doc); err != nil {
		return doc, &InvalidError{Msg: "invalid policy file"}
	}
	var trailing json.RawMessage
	if decoder.Decode(&trailing) != io.EOF {
		return doc, &InvalidError{Msg: "policy file must contain one JSON document"}
	}
	return doc, doc.validate()
}

func (doc *shareDocument) validate() error {
	if doc.Format != shareFormat || doc.Version != shareVersion {
		return &InvalidError{Msg: "unsupported policy file format or version"}
	}
	doc.Name = strings.TrimSpace(doc.Name)
	if err := (Policy{Name: doc.Name, Mode: doc.Mode, ListID: "new"}).Validate(); err != nil {
		return &InvalidError{Msg: err.Error()}
	}
	if doc.Rules == nil {
		return &InvalidError{Msg: "policy rules must be an array"}
	}
	if len(doc.Rules) > rules.MaxListRules || rules.OwnRules(doc.Rules) > rules.MaxRules {
		return &InvalidError{Rule: true, Msg: fmt.Sprintf("policy rules exceed the limit of %d own rules or %d total rules", rules.MaxRules, rules.MaxListRules)}
	}
	seen := make(map[string]bool, len(doc.Rules))
	for i, rule := range doc.Rules {
		switch rule.Kind {
		case rules.Domain, rules.DomainWildcard, rules.IP, rules.CIDR:
		default:
			return shareRuleError(i, "unsupported rule type")
		}
		n, err := rules.Normalize(rule)
		if err != nil {
			return shareRuleError(i, "invalid value, comment, or preset ID")
		}
		if seen[n.Key()] {
			return shareRuleError(i, "duplicate rule")
		}
		seen[n.Key()] = true
		doc.Rules[i] = n
	}
	return nil
}

func shareRuleError(index int, message string) error {
	return &InvalidError{Rule: true, Msg: fmt.Sprintf("policy rule %d: %s", index+1, message)}
}
