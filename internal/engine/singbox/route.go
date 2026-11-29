package singbox

import (
	"path/filepath"
	"regexp"

	"customvpnclient/internal/policy"
	"customvpnclient/internal/rules"
)

// blacklistRoute sends the targets of the route rule-set direct; everything else keeps the
// exit (FR-006). The rule comes after hijack-dns, so DNS is always answered by sing-box.
func blacklistRoute(r *routeCfg, dir string) {
	r.RuleSet = append(r.RuleSet, localSet(dir, RouteSetTag))
	r.Rules = append(r.Rules, routeRule{Action: "route", RuleSet: []string{RouteSetTag}, Outbound: "bypass"})
	// sing-box decides at start whether to look up processes; a live edit may add the first app
	// rule, so lookups are always on.
	r.FindProcess = true
}

func localSet(dir, tag string) ruleSetRef {
	return ruleSetRef{Type: "local", Tag: tag, Format: "source", Path: filepath.Join(dir, tag+".json")}
}

// routeRules is the content of the route rule-set: addresses and names in one headless rule
// (sing-box ORs those items), applications in another (process items would be ANDed with them).
// Names match what sing-box sniffs (TLS SNI, HTTP host) or maps back from DNS answers it served.
func routeRules(p policy.Plan) []headless {
	out := []headless{}
	h := headless{Domain: p.Domains, DomainSuffix: p.Suffixes}
	for _, pr := range p.Prefixes {
		h.IPCIDR = append(h.IPCIDR, pr.String())
	}
	if len(h.IPCIDR)+len(h.Domain)+len(h.DomainSuffix) > 0 {
		out = append(out, h)
	}
	var apps []string
	for _, a := range p.Apps {
		apps = append(apps, appRegex(a))
	}
	if len(apps) > 0 {
		out = append(out, headless{ProcessPathRegex: apps})
	}
	return out
}

// appRegex matches an app rule's folder subtree, or only the executable itself where
// rules.AppScope says so (FR-008a). Case-insensitive like Windows paths, which process_path is not.
func appRegex(path string) string {
	if folder, whole := rules.AppScope(path); whole {
		return `(?i)^` + regexp.QuoteMeta(folder+`\`)
	}
	return `(?i)^` + regexp.QuoteMeta(path) + `$`
}
