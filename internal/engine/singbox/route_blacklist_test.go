package singbox

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"splitway/internal/engine"
	"splitway/internal/policy"
	"splitway/internal/rules"
)

// goldenRuleDir is the rule-set directory in golden configs (production: the service work dir).
const goldenRuleDir = `C:\ProgramData\Splitway\run`

var lanDNS = addrs("192.168.1.1")

// corpusPlan compiles the shared evaluator corpus (tests/testdata/rules/corpus.json) in mode.
func corpusPlan(mode rules.Mode, allowLocal bool) policy.Plan {
	must := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	b, err := os.ReadFile("../../../tests/testdata/rules/corpus.json")
	must(err)
	var c struct {
		Rules       []rules.Rule        `json:"rules"`
		Resolutions map[string][]string `json:"resolutions"`
	}
	must(json.Unmarshal(b, &c))
	list, err := rules.NormalizeAll(c.Rules)
	must(err)
	res := rules.Resolutions{}
	for k, v := range c.Resolutions {
		res[k] = addrs(v...)
	}
	pol := policy.New("p", "corpus", "bl", "wl")
	pol.Mode, pol.AllowLocalNetwork = mode, allowLocal
	return policy.BuildPlan(pol, list, res)
}

func init() {
	// Golden and sing-box check tests run these too.
	cases["awg-blacklist-corpus"] = Input{Exit: awgExit, Plan: corpusPlan(rules.Blacklist, true), LocalDNS: lanDNS, RuleDir: goldenRuleDir}
	// An exit with IPv6 lifts ipv4_only for the VPN resolver, never for bypassed names (lab 2026-11-29).
	cases["ovpn-blacklist-ipv6"] = Input{Exit: engine.Exit{Interface: "OpenVPN Data Channel Offload", DNS: addrs("10.8.0.1"),
		ServerIPs: addrs("203.0.113.5"), HasIPv6: true}, Plan: corpusPlan(rules.Blacklist, true), LocalDNS: lanDNS, RuleDir: goldenRuleDir}
	cases["awg-blacklist-empty-nolocal"] = Input{Exit: awgExit, Plan: policy.Plan{Mode: rules.Blacklist}, LocalDNS: lanDNS, RuleDir: goldenRuleDir}
}

type headlessRule struct {
	IPCIDR           []string `json:"ip_cidr"`
	Domain           []string `json:"domain"`
	DomainSuffix     []string `json:"domain_suffix"`
	ProcessPathRegex []string `json:"process_path_regex"`
}

type ruleSetView struct {
	Version int            `json:"version"`
	Rules   []headlessRule `json:"rules"`
}

func readRuleSet(t *testing.T, files map[string][]byte, name string) ruleSetView {
	t.Helper()
	b, ok := files[name]
	if !ok {
		t.Fatalf("rule-set %s not produced (have %v)", name, keys(files))
	}
	var rs ruleSetView
	if err := json.Unmarshal(b, &rs); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return rs
}

func keys(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func TestBlacklistRouteRules(t *testing.T) {
	in := cases["awg-blacklist-corpus"]
	c, raw := compile(t, in)
	var ruleSets struct {
		Route struct {
			RuleSet []struct {
				Type, Tag, Format, Path string
			} `json:"rule_set"`
			FindProcess bool `json:"find_process"`
		} `json:"route"`
	}
	if err := json.Unmarshal(raw, &ruleSets); err != nil {
		t.Fatal(err)
	}
	if !ruleSets.Route.FindProcess {
		t.Error("find_process must be on, or app rules added by a live edit never match")
	}
	var route bool
	for _, rs := range ruleSets.Route.RuleSet {
		if rs.Tag == RouteSetTag && rs.Type == "local" && rs.Format == "source" &&
			rs.Path == filepath.Join(goldenRuleDir, RouteSetTag+".json") {
			route = true
		}
	}
	if !route {
		t.Fatalf("route rule-set not declared as a local source file: %+v", ruleSets.Route.RuleSet)
	}
	// The listed targets go direct; everything else keeps the exit (FR-006).
	last := c.Route.Rules[len(c.Route.Rules)-1]
	if last["outbound"] != "bypass" || !slices.Equal(anyStrings(last["rule_set"]), []string{RouteSetTag}) {
		t.Errorf("last route rule %v, want rule_set %s -> bypass", last, RouteSetTag)
	}
	if c.Route.Final != "vpn" {
		t.Errorf("final %q, want vpn", c.Route.Final)
	}
	// DNS must be hijacked before the rule-set decides, or listed resolvers could be reached raw.
	if c.Route.Rules[1]["action"] != "hijack-dns" {
		t.Errorf("hijack-dns must come before the rule-set: %v", c.Route.Rules)
	}
	// Server addresses always bypass: they stay outside the TUN in every mode.
	if !slices.Contains(c.Inbounds[0].RouteExcludeAddress, "198.51.100.77/32") {
		t.Error("VPN server not excluded from the TUN")
	}
}

func TestBlacklistRuleSetContent(t *testing.T) {
	files, err := RuleSetFiles(corpusPlan(rules.Blacklist, true))
	if err != nil {
		t.Fatal(err)
	}
	rs := readRuleSet(t, files, RouteSetTag+".json")
	var ips, domains, suffixes, apps []string
	for _, r := range rs.Rules {
		ips = append(ips, r.IPCIDR...)
		domains = append(domains, r.Domain...)
		suffixes = append(suffixes, r.DomainSuffix...)
		apps = append(apps, r.ProcessPathRegex...)
		if len(r.ProcessPathRegex) > 0 && len(r.IPCIDR)+len(r.Domain)+len(r.DomainSuffix) > 0 {
			t.Error("process and address items in one headless rule are ANDed by sing-box; keep them apart")
		}
	}
	for _, want := range []string{"203.0.113.7/32", "10.0.0.0/8", "2001:db8::/32", "198.51.100.10/32", "198.51.100.30/32"} {
		if !slices.Contains(ips, want) {
			t.Errorf("ip_cidr lacks %s: %v", want, ips)
		}
	}
	if !slices.Contains(domains, "mybank.example") || !slices.Contains(suffixes, ".mybank.example") || !slices.Contains(suffixes, ".api.mybank.example") {
		t.Errorf("domains %v, suffixes %v", domains, suffixes)
	}
	// App rules: folder subtree, except executables in a top-level folder or under Windows
	// (FR-008a); always case-insensitive like Windows paths.
	match := func(path string) bool {
		for _, a := range apps {
			if regexp.MustCompile(a).MatchString(path) {
				return true
			}
		}
		return false
	}
	for path, want := range map[string]bool{
		`C:\Games\Game\game.exe`:          true,
		`c:\games\game\bin\helper.exe`:    true, // same folder subtree
		`C:\Games\Gamer\game.exe`:         false,
		`C:\Games\other.exe`:              false,
		`C:\Tools\tool.exe`:               true,
		`C:\Tools\other.exe`:              false, // top-level folder: only the executable itself
		`C:\Windows\System32\curl.exe`:    true,
		`C:\Windows\System32\cmd.exe`:     false,
		`C:\Windows\System32\curl.exe.ba`: false,
	} {
		if got := match(path); got != want {
			t.Errorf("%s: matched %v, want %v (regexes %q)", path, got, want, apps)
		}
	}
}

func TestBlacklistEmptyListStillDeclaresRuleSet(t *testing.T) {
	// An empty list is valid; the rule-set exists so a live edit can fill it (FR-011).
	files, err := RuleSetFiles(policy.Plan{Mode: rules.Blacklist})
	if err != nil {
		t.Fatal(err)
	}
	if rs := readRuleSet(t, files, RouteSetTag+".json"); len(rs.Rules) != 0 {
		t.Errorf("empty list produced rules: %+v", rs.Rules)
	}
	if files, _ := RuleSetFiles(policy.Plan{Mode: rules.Off}); len(files) != 0 {
		t.Errorf("mode off needs no rule-sets: %v", keys(files))
	}
}

func TestRuleSetsGolden(t *testing.T) {
	files, err := RuleSetFiles(corpusPlan(rules.Blacklist, true))
	if err != nil {
		t.Fatal(err)
	}
	for name, got := range files {
		path := filepath.Join(goldenDir, "blacklist-corpus."+name)
		if *update {
			if err := os.WriteFile(path, got, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("golden missing (go test -update): %v", err)
		}
		if !bytes.Equal(bytes.TrimSpace(want), bytes.TrimSpace(got)) {
			t.Errorf("golden mismatch for %s\n got: %s", name, got)
		}
	}
}

// TestRuleSetsMatchInSingBox asks the pinned sing-box which targets its rule-set matches, so the
// compiled rule-set agrees with the evaluator on the corpus addresses and names.
func TestRuleSetsMatchInSingBox(t *testing.T) {
	if _, err := os.Stat(pinnedBinary); err != nil {
		t.Skip("pinned sing-box not fetched (go run ./tools/fetchengines)")
	}
	dir := t.TempDir()
	if err := WriteRuleSets(dir, corpusPlan(rules.Blacklist, true)); err != nil {
		t.Fatal(err)
	}
	route := filepath.Join(dir, RouteSetTag+".json")
	if out, err := exec.Command(pinnedBinary, "rule-set", "compile", route, "-o", filepath.Join(dir, "x.srs")).CombinedOutput(); err != nil {
		t.Fatalf("rule-set compile: %v\n%s", err, out)
	}
	for target, want := range map[string]bool{
		"mybank.example":        true,
		"www.mybank.example":    true,
		"api.mybank.example":    true,
		"evilmybank.example":    false,
		"unlisted.example":      false,
		"203.0.113.7":           true,
		"10.20.1.1":             true,
		"198.51.100.10":         true,
		"192.0.2.50":            false,
		"2001:db8::1":           true,
		"2001:db9::1":           false,
		"v1.api.mybank.example": true,
	} {
		out, _ := exec.Command(pinnedBinary, "rule-set", "match", "--disable-color", route, target).CombinedOutput()
		if got := strings.Contains(string(out), "match rules"); got != want {
			t.Errorf("%s: sing-box matched %v, want %v (%s)", target, got, want, bytes.TrimSpace(out))
		}
	}
}

func anyStrings(v any) []string {
	var out []string
	if vs, ok := v.([]any); ok {
		for _, s := range vs {
			out = append(out, s.(string))
		}
	}
	return out
}

// appsIPv6Reject returns the index of the rule that refuses bypassed applications' IPv6, or -1.
func appsIPv6Reject(t *testing.T, c cfg) int {
	t.Helper()
	for i, r := range c.Route.Rules {
		if r["action"] == "reject" && r["ip_version"] == float64(6) && slices.Equal(anyStrings(r["rule_set"]), []string{AppSetTag}) {
			return i
		}
	}
	return -1
}

// TestBlacklistAppsIPv4Only: on an exit with IPv6 the Windows resolver hands bypassed
// applications AAAA answers from the VPN resolver; their IPv6 must be refused at once so they
// fall back to IPv4 instead of hanging on a physical network without IPv6 (US12).
func TestBlacklistAppsIPv4Only(t *testing.T) {
	c, raw := compile(t, cases["ovpn-blacklist-ipv6"])
	i := appsIPv6Reject(t, c)
	if i < 0 {
		t.Fatalf("no IPv6 reject for app rules: %v", c.Route.Rules)
	}
	r := c.Route.Rules[i]
	// Before sniff: a TUN connection rejected after sniffing is already accepted and only closed.
	if i != 0 {
		t.Errorf("app IPv6 reject at %d, want 0 (before sniff): %v", i, c.Route.Rules)
	}
	if r["no_drop"] != true || r["method"] != nil {
		t.Errorf("reject must answer with RST every time (no_drop, default method): %v", r)
	}
	var decl struct {
		Route struct {
			RuleSet []struct{ Tag, Path string } `json:"rule_set"`
		} `json:"route"`
	}
	if err := json.Unmarshal(raw, &decl); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(decl.Route.RuleSet, func(s struct{ Tag, Path string }) bool {
		return s.Tag == AppSetTag && s.Path == filepath.Join(goldenRuleDir, AppSetTag+".json")
	}) {
		t.Errorf("apps rule-set not declared: %+v", decl.Route.RuleSet)
	}

	for _, name := range []string{"awg-blacklist-corpus", "ovpn-whitelist-ipv6-nolocal", "ovpn-off-ipv6"} {
		if c, _ := compile(t, cases[name]); appsIPv6Reject(t, c) >= 0 {
			t.Errorf("%s: app IPv6 reject present; only blacklist on an IPv6 exit needs it", name)
		}
	}
}

func TestAppsRuleSetContent(t *testing.T) {
	files, err := RuleSetFiles(corpusPlan(rules.Blacklist, true))
	if err != nil {
		t.Fatal(err)
	}
	route, apps := readRuleSet(t, files, RouteSetTag+".json"), readRuleSet(t, files, AppSetTag+".json")
	var want []string
	for _, r := range route.Rules {
		want = append(want, r.ProcessPathRegex...)
	}
	var got []string
	for _, r := range apps.Rules {
		got = append(got, r.ProcessPathRegex...)
		if len(r.IPCIDR)+len(r.Domain)+len(r.DomainSuffix) > 0 {
			t.Errorf("apps rule-set holds address items; an IPv6 CIDR rule must stay bypassed, not rejected: %+v", r)
		}
	}
	if len(want) == 0 || !slices.Equal(got, want) {
		t.Errorf("apps rule-set %q, want the route rule-set's apps %q", got, want)
	}
	// Empty plan: the file still exists, so a live edit adding the first app rule only rewrites it.
	files, _ = RuleSetFiles(policy.Plan{Mode: rules.Blacklist})
	if rs := readRuleSet(t, files, AppSetTag+".json"); len(rs.Rules) != 0 {
		t.Errorf("empty plan produced app rules: %+v", rs.Rules)
	}
}
