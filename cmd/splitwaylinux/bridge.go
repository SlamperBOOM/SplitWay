//go:build (linux && !android) || darwin

package main

import (
	"net/netip"
	"splitway/internal/engine/singbox"
	"splitway/internal/ipc"
	"splitway/internal/policy"
	"splitway/internal/rules"
	"splitway/internal/store"
)

func (v *VPN) editingBlocked() bool { v.mu.Lock(); defer v.mu.Unlock(); return v.stop != nil }

func (v *VPN) ListProfiles() ([]Profile, error) {
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	return v.lib.ListProfiles()
}

func (v *VPN) ImportProfile(content, sourceName string) (Profile, error) {
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	defer v.changed()
	return v.lib.ImportProfile(content, sourceName)
}

func (v *VPN) UpdateProfile(id, name string, killSwitch bool) (Profile, error) {
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	result, err := v.lib.UpdateProfile(id, name, killSwitch)
	if err == nil {
		v.requestApply()
		v.changed()
	}
	return result, err
}

func (v *VPN) DeleteProfile(id string) error {
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	if v.editingBlocked() {
		return errBusy
	}
	if v.inUse(id) {
		return errBusy
	}
	defer v.changed()
	return v.lib.DeleteProfile(id)
}

func (v *VPN) SetProfilePolicy(id, policyID string) (Profile, error) {
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	result, err := v.lib.SetProfilePolicy(id, policyID)
	if err == nil {
		v.requestApply()
		v.changed()
	}
	return result, err
}

func (v *VPN) ListPolicies() ([]policy.Policy, error) {
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	return v.lib.ListPolicies()
}

func (v *VPN) GetPolicy(id string) (policy.Policy, error) {
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	return v.lib.GetPolicy(id)
}

func (v *VPN) CreatePolicy(name string, mode rules.Mode) (policy.Policy, error) {
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	return v.lib.CreatePolicy(name, mode)
}

func (v *VPN) SavePolicy(p policy.Policy) (policy.Policy, error) {
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	result, err := v.lib.SavePolicy(p)
	if err == nil {
		v.requestApply()
		v.changed()
	}
	return result, err
}

func (v *VPN) DeletePolicy(id string) error {
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	if v.editingBlocked() {
		return errBusy
	}
	return v.lib.DeletePolicy(id)
}

func (v *VPN) GetRuleList(id string) (rules.List, error) {
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	return v.lib.GetRuleList(id)
}

func (v *VPN) NormalizeRule(r rules.Rule) (*rules.Rule, error) { return v.lib.NormalizeRule(r) }

func (v *VPN) SaveRuleList(l rules.List) (rules.List, error) {
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	result, err := v.lib.SaveRuleList(l)
	if err == nil {
		v.requestApply()
		v.changed()
	}
	return result, err
}

func (v *VPN) Explain(id string, kind rules.Kind, value string) (policy.Explanation, error) {
	v.dataMu.Lock()
	preview, err := v.lib.Explain(id, kind, value)
	state := v.Status()
	if err != nil || v.lookupConnected == nil || kind == rules.App || preview.Target == "" || state.State != "Connected" || state.ProfileID != id {
		v.dataMu.Unlock()
		return preview, err
	}
	profiles, i, err := v.lib.lookup(id)
	if err != nil {
		v.dataMu.Unlock()
		return preview, err
	}
	pol, list, err := v.lib.routes(profiles[i].PolicyID)
	v.dataMu.Unlock()
	if err != nil {
		return preview, err
	}
	target := rules.Target{}
	if ip, e := netip.ParseAddr(preview.Target); e == nil {
		target.IP = ip
	} else {
		target.Domain = preview.Target
	}
	// Only the explicit checker can issue a desktop lookup. The preview
	// remains local without an established connection for this profile.
	x := policy.Explainer{
		PolicyOf: func(string) (policy.Policy, bool, error) { return pol, true, nil },
		Lists:    func(string) (rules.List, error) { return rules.List{Rules: list}, nil },
		Resolver: &policy.Resolver{Lookup: v.lookupConnected},
	}
	answer, err := x.Explain(v.context(), id, target)
	if err != nil {
		return preview, err
	}
	after := v.Status()
	if after.State != "Connected" || after.ProfileID != state.ProfileID || after.StartedAt != state.StartedAt {
		return preview, nil
	}
	answer.Target = preview.Target
	if target.IP == singbox.ProxyDNS {
		return preview, nil
	}
	return answer, nil
}

func (v *VPN) GetSettings() (store.Settings, error) {
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	return v.lib.GetSettings()
}

func (v *VPN) SetSettings(change ipc.SettingsParams) (store.Settings, error) {
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	defer v.changed()
	s, err := v.lib.SetSettings(change)
	if err == nil && change.PresetUpdates != nil && !*change.PresetUpdates {
		v.presetUpdates.stop()
	}
	if err == nil && (change.AutoDownload != nil || change.UpdateCheck != nil) {
		if s.UpdateCheck != "on" {
			v.release.stop()
		} else if !s.AutoDownload {
			v.release.download.stopAutomatic()
		}
		select {
		case v.releaseWake <- struct{}{}:
		default:
		}
	}
	return s, err
}
