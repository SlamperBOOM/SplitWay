package singbox

import (
	"encoding/json"
	"os"
	"path/filepath"

	"splitway/internal/policy"
	"splitway/internal/rules"
)

// Rule-set tags; each lives in <RuleDir>/<tag>.json.
const (
	RouteSetTag = "cvpn-route"
	DNSSetTag   = "cvpn-dns"
	AppSetTag   = "cvpn-apps" // app rules only, for the IPv6 reject of bypassed applications (US12)
)

// ruleSetVersion 3 is the source format of sing-box 1.11+ (S-2 used it with 1.14.4).
const ruleSetVersion = 3

// headless is one rule of a source rule-set.
type headless struct {
	IPCIDR           []string `json:"ip_cidr,omitempty"`
	Domain           []string `json:"domain,omitempty"`
	DomainSuffix     []string `json:"domain_suffix,omitempty"`
	ProcessPath      []string `json:"process_path,omitempty"`
	ProcessPathRegex []string `json:"process_path_regex,omitempty"`
}

type ruleSetFile struct {
	Version int        `json:"version"`
	Rules   []headless `json:"rules"`
}

// RuleSetFiles returns the rule-set files (name to content) for p; none in mode off. An empty
// list still yields empty rule-sets, so a later live edit only rewrites files.
func RuleSetFiles(p policy.Plan) (map[string][]byte, error) {
	if p.Mode != rules.Blacklist && p.Mode != rules.Whitelist {
		return map[string][]byte{}, nil
	}
	files := map[string][]byte{}
	for tag, rs := range map[string][]headless{RouteSetTag: routeRules(p), DNSSetTag: dnsRules(p), AppSetTag: appRules(p)} {
		b, err := json.MarshalIndent(ruleSetFile{Version: ruleSetVersion, Rules: rs}, "", "  ")
		if err != nil {
			return nil, err
		}
		files[tag+".json"] = append(b, '\n')
	}
	return files, nil
}

// WriteRuleSets writes p's rule-set files into dir. Each file is written beside its target and
// renamed over it, so sing-box never reads half a file; its file watch applies the change in
// about a second (S-2: 0.8 s), without touching open connections (FR-011).
func WriteRuleSets(dir string, p policy.Plan) error {
	files, err := RuleSetFiles(p)
	if err != nil {
		return err
	}
	for name, b := range files {
		tmp := filepath.Join(dir, name+".tmp")
		if err := os.WriteFile(tmp, b, 0o600); err != nil {
			return err
		}
		if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	return nil
}

// RemoveRuleSets deletes the rule-set files from dir.
func RemoveRuleSets(dir string) {
	if dir == "" {
		return
	}
	for _, tag := range []string{RouteSetTag, DNSSetTag, AppSetTag} {
		_ = os.Remove(filepath.Join(dir, tag+".json"))
	}
}
