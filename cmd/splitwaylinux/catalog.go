//go:build (linux && !android) || darwin

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"time"

	"splitway/internal/ipc"
	"splitway/internal/profile"
	"splitway/internal/rules"
	"splitway/internal/store"
	"splitway/internal/subscription"
	"splitway/rules/presets"
)

func (v *VPN) context() context.Context {
	if v.ctx == nil {
		return context.Background()
	}
	return v.ctx
}

// The business rules, revision checks and event names are shared with
// the Windows service. These handlers execute as the logged-in user.
func (v *VPN) setupCatalog() {
	v.catalogInit.Do(func() {
		l := v.lib
		changed := func() { v.requestApply() }
		ipc.RegisterPolicy(l.local, l.policies, changed)
		ipc.RegisterPresets(l.local, &rules.Catalog{Embedded: presets.Files, Dir: filepath.Join(l.data.Dir, "presets")}, l.policies, changed)
		l.subscriptions.Fetch = func(ctx context.Context, u string) ([]byte, http.Header, error) {
			return subscription.Fetch(ctx, nil, u, v.AppVersion())
		}
		l.subscriptions.Connected = func() string { return v.Status().ProfileID }
		ipc.RegisterSubscription(l.local, l.subscriptions, func(name string, data any) { v.notify(name, data) })
	})
}

func (v *VPN) notify(name string, data any) {
	if name != "session.traffic" {
		v.changed()
	}
	if name == "session.failover" {
		v.logEvent("backup selected")
		v.notice(store.NotifyFailover, "Switching to the backup profile.", "Переключаемся на резервный профиль.")
	}
	if v.emit != nil {
		v.emit(name, data)
	}
}
func (v *VPN) call(method string, params, result any) error {
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	v.setupCatalog()
	if err := v.lib.open(); err != nil {
		return err
	}
	value, err := invoke[any](v.context(), v.lib.local, method, params)
	if err != nil || result == nil {
		return err
	}
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, result)
}
func (v *VPN) SetFailover(id, backup string) (Profile, error) {
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	return v.lib.modify(id, profile.Update{FailoverProfileID: &backup})
}
func (v *VPN) maintainSubscriptions() {
	timer := time.NewTimer(4 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-v.context().Done():
			return
		case <-timer.C:
		}
		v.refreshDue()
		timer.Reset(time.Minute)
	}
}
func (v *VPN) refreshDue() {
	v.dataMu.Lock()
	v.setupCatalog()
	if err := v.lib.open(); err != nil {
		v.dataMu.Unlock()
		return
	}
	due := v.lib.subscriptions.Due(time.Now())
	v.dataMu.Unlock()
	for _, id := range due {
		if v.context().Err() != nil {
			return
		}
		_, _ = v.RefreshSubscription(id)
	}
}
func (v *VPN) ListPresets() ([]ipc.PresetInfo, error) {
	var ps []ipc.PresetInfo
	err := v.call("rules.presets.list", nil, &ps)
	return ps, err
}

// PendingPresetPolicies returns only local changes that still need confirmation.
func (v *VPN) PendingPresetPolicies() (map[string]ipc.PresetBatchPreview, error) {
	var pending map[string]ipc.PresetBatchPreview
	err := v.call("rules.presets.pending", nil, &pending)
	return pending, err
}

func (v *VPN) PreviewPresetPolicies(presetID string) (ipc.PresetBatchPreview, error) {
	var preview ipc.PresetBatchPreview
	err := v.call("rules.presets.previewAll", ipc.PresetBatchParams{PresetID: presetID}, &preview)
	return preview, err
}

func (v *VPN) ConfirmPresetPolicies(presetID, revision string) error {
	return v.call("rules.presets.applyAll", ipc.PresetBatchParams{PresetID: presetID, Revision: revision}, nil)
}

// PreviewPreset computes the effects on a single policy without writing it.
func (v *VPN) PreviewPreset(listID, presetID string) (ipc.PresetPreview, error) {
	var preview ipc.PresetPreview
	err := v.call("rules.presets.preview", ipc.PresetApplyParams{ListID: listID, PresetID: presetID}, &preview)
	return preview, err
}

// ConfirmPreset applies an update if its preview still matches.
func (v *VPN) ConfirmPreset(listID, presetID, revision string) (ipc.PresetApplyResult, error) {
	var result ipc.PresetApplyResult
	if revision == "" {
		return result, errors.New("a preset preview is required")
	}
	err := v.call("rules.presets.apply", ipc.PresetApplyParams{ListID: listID, PresetID: presetID, Revision: revision}, &result)
	return result, err
}

func (v *VPN) ApplyPreset(listID, presetID string) (ipc.PresetApplyResult, error) {
	var r ipc.PresetApplyResult
	err := v.call("rules.presets.apply", ipc.PresetApplyParams{ListID: listID, PresetID: presetID}, &r)
	return r, err
}

// ImportRules adds (mode "append") or replaces (mode "replace") a list's rules from text.
func (v *VPN) ImportRules(listID, content, mode, version string) (rules.ImportResult, error) {
	var r rules.ImportResult
	err := v.call("rules.import", ipc.RulesImportParams{ListID: listID, Content: content, Mode: mode, Version: &version}, &r)
	return r, err
}

// ExportRules returns a list as text.
func (v *VPN) ExportRules(listID string) (string, error) {
	var r ipc.ExportResult
	err := v.call("rules.export", ipc.RulesExportParams{ListID: listID}, &r)
	return r.Content, err
}

func (v *VPN) Subscriptions() ([]subscription.Subscription, error) {
	var subs []subscription.Subscription
	err := v.call("subscription.list", nil, &subs)
	return subs, err
}

// AddSubscription adds a subscription by its https URL and fetches it (up to 15 s).
func (v *VPN) AddSubscription(url string) (subscription.Subscription, error) {
	var r ipc.SubscriptionResult
	err := v.call("subscription.add", ipc.SubscriptionAddParams{URL: url}, &r)
	return r.Subscription, err
}

// RefreshSubscription fetches a subscription now.
func (v *VPN) RefreshSubscription(id string) (subscription.Subscription, error) {
	var r ipc.SubscriptionResult
	err := v.call("subscription.refresh", ipc.IDParams{ID: id}, &r)
	return r.Subscription, err
}

// ConfirmSubscriptionTLS retries only the TLS change the user just reviewed.
func (v *VPN) ConfirmSubscriptionTLS(id, revision string) (subscription.Subscription, error) {
	var r ipc.SubscriptionResult
	err := v.call("subscription.refresh", ipc.SubscriptionRefreshParams{ID: id, TLSRevision: revision}, &r)
	return r.Subscription, err
}

// DeleteSubscription removes a subscription; deleteProfiles also deletes its profiles (except
// the connected one), otherwise they stay as ordinary profiles.
func (v *VPN) DeleteSubscription(id string, deleteProfiles bool) error {
	return v.call("subscription.delete", ipc.SubscriptionDeleteParams{ID: id, DeleteProfiles: deleteProfiles}, nil)
}
