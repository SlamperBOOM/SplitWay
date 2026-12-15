package singbox

import (
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"splitway/internal/policy"
	"splitway/internal/rules"
)

func TestPolicyFilesLifecycle(t *testing.T) {
	files := PolicyFiles{Dir: t.TempDir()}
	plan := policy.Plan{Mode: rules.Whitelist, Domains: []string{"inside.example"}}
	compilePlan := func() config {
		t.Helper()
		raw, err := files.Compile(awgExit, plan, lanDNS)
		if err != nil {
			t.Fatal(err)
		}
		var c config
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := compilePlan()
	routePath := filepath.Join(files.Dir, RouteSetTag+".json")
	if c.Route.Final != "bypass" || !slices.ContainsFunc(c.Route.RuleSet, func(r ruleSetRef) bool {
		return r.Tag == RouteSetTag && r.Path == routePath
	}) {
		t.Fatalf("wrong whitelist config: %+v", c.Route)
	}

	for _, ip := range []string{"10.55.3.2/32", "10.55.3.3/32"} {
		plan.Prefixes = []netip.Prefix{netip.MustParsePrefix(ip)}
		if err := files.Update(plan); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(routePath)
		if err != nil {
			t.Fatal(err)
		}
		var set ruleSetFile
		if err := json.Unmarshal(b, &set); err != nil {
			t.Fatal(err)
		}
		if len(set.Rules) != 1 || !slices.Equal(set.Rules[0].IPCIDR, []string{ip}) || !slices.Equal(set.Rules[0].Domain, plan.Domains) {
			t.Fatalf("stale or missing route after update: %+v", set)
		}
		if !slices.ContainsFunc(compilePlan().Route.Rules, func(r routeRule) bool {
			return r.Outbound == "vpn" && slices.Contains(r.IPCIDR, ip)
		}) {
			t.Fatalf("resolved address %s missing from protected routes", ip)
		}
	}

	files.Clear()
	for _, tag := range []string{RouteSetTag, DNSSetTag, AppSetTag} {
		if _, err := os.Stat(filepath.Join(files.Dir, tag+".json")); !os.IsNotExist(err) {
			t.Errorf("rule-set %q not cleared: %v", tag, err)
		}
	}
	plan = policy.Plan{Mode: rules.Off}
	if route := compilePlan().Route; route.Final != "vpn" || len(route.RuleSet) != 0 {
		t.Errorf("unexpected no-policy config: %+v", route)
	}
}
