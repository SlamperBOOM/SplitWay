package wfp

import (
	"splitway/internal/platform/windows"
	"splitway/internal/policy"
)

// Protector binds the service's trusted binaries and tunnel to the WFP plan.
func Protector(filters windows.FilterManager, tun string, apps ...string) func(policy.Protection) error {
	return func(p policy.Protection) error {
		fs, err := Plan(Input{
			SidecarApps:  apps,
			TunInterface: tun,
			Mandatory:    p.Mandatory,
			ProbeTargets: p.ProbeTargets,
			ExitHasIPv6:  p.ExitHasIPv6,
			Transition:   p.Transition,
		})
		if err != nil {
			return err
		}
		return filters.Apply(fs)
	}
}
