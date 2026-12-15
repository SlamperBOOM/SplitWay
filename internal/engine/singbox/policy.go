package singbox

import (
	"net/netip"

	"splitway/internal/engine"
	"splitway/internal/policy"
)

// PolicyFiles binds compilation and live updates to the same rule directory.
type PolicyFiles struct {
	Dir        string
	ProxyStats bool
}

func (f PolicyFiles) Compile(exit engine.Exit, plan policy.Plan, localDNS []netip.Addr) ([]byte, error) {
	return Compile(Input{Exit: exit, Plan: plan, LocalDNS: localDNS, RuleDir: f.Dir, ProxyStats: f.ProxyStats})
}

func (f PolicyFiles) Update(plan policy.Plan) error { return WriteRuleSets(f.Dir, plan) }

func (f PolicyFiles) Clear() { RemoveRuleSets(f.Dir) }
