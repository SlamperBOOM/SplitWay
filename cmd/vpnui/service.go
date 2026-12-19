package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
	win "golang.org/x/sys/windows"

	"splitway/internal/backup"
	"splitway/internal/ipc"
	"splitway/internal/platform/windows"
	"splitway/internal/policy"
	"splitway/internal/profile"
	"splitway/internal/rules"
	"splitway/internal/session"
	"splitway/internal/store"
	"splitway/internal/subscription"
)

// clientVersion is stamped by installer/build.ps1 (-X main.clientVersion).
var clientVersion = "1.0.0-dev"

// Link describes the GUI's connection to the privileged service.
type Link struct {
	Up     bool   `json:"up"`
	Reason string `json:"reason,omitempty"` // SERVICE_NOT_RUNNING, INSUFFICIENT_RIGHTS, or a message
	// Starting: the GUI asked Windows to start the service less than startWait ago (T142).
	Starting bool `json:"starting,omitempty"`
}

// startWait is how long a start asked by the GUI shows as "Starting the VPN service…".
const startWait = 30 * time.Second

// VPN is the Wails service the frontend calls as main.VPN.<Method>. It holds no secrets and
// does nothing privileged: every action is a typed request to vpnsvc (Constitution V).
type VPN struct {
	release       releaseState
	submitNotice  func(notifications.NotificationOptions) error
	windowActive  func() bool
	presetUpdates presetUpdateState
	app           *application.App
	pipe          string

	shareMu        sync.Mutex // excludes clipboard polling until the helper exits
	pendingShare   pendingShare
	sharedSeq      uint32
	commandMu      sync.Mutex
	mu             sync.Mutex
	c              *ipc.Client
	snap           Snapshot
	pendingTraffic *session.TrafficEvent
	stateVersion   uint64 // guards refresh against newer session events
	listeners      []func(prev, next Snapshot)
	startingUntil  time.Time
	dismissed      map[[32]byte]struct{} // SHA-256 of clipboard texts not to offer again
	backupPath     string                // the backup file the user picked for ImportBackup
}

// ServiceStartup keeps a pipe connection open in the background.
func (v *VPN) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	v.app = application.Get()
	if v.UpdateProgress().Phase == updateInstalling {
		time.AfterFunc(startWait, func() {
			if ctx.Err() == nil && v.release.download.verifyStartup(clientVersion, "") {
				v.emitUpdateProgress()
			}
		})
	}
	// With keepRunning off the service starts on demand: the GUI starts it (no UAC prompt, see
	// windows.GrantGUIControl). Already running is not an error.
	go func() {
		if err := v.startService(windows.StartFromGUI, time.Now()); err != nil {
			log.Printf("start service: %v", err)
		}
	}()
	go v.loop(ctx)
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				v.checkRelease(ctx)
			}
		}
	}()
	return nil
}

// startService runs start and shows the down link as starting until the pipe answers, start
// fails, or startWait passes.
func (v *VPN) startService(start func() error, now time.Time) error {
	v.mu.Lock()
	v.startingUntil = now.Add(startWait)
	v.mu.Unlock()
	if l := v.Snapshot().Link; !l.Up {
		v.setLink(v.downLink(l.Reason, now))
	}
	err := start()
	if err != nil {
		v.mu.Lock()
		v.startingUntil = time.Time{}
		v.mu.Unlock()
		if l := v.Snapshot().Link; !l.Up {
			v.setLink(v.downLink(l.Reason, now))
		}
	}
	return err
}

// downLink is the link while the pipe does not answer.
func (v *VPN) downLink(reason string, now time.Time) Link {
	v.mu.Lock()
	defer v.mu.Unlock()
	return Link{Reason: reason, Starting: now.Before(v.startingUntil)}
}

func (v *VPN) loop(ctx context.Context) {
	for ctx.Err() == nil {
		c, err := v.dial(ctx)
		if err != nil {
			v.setLink(v.downLink(reason(err), time.Now()))
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
			continue
		}
		v.mu.Lock()
		v.c = c
		v.mu.Unlock()
		v.setLink(Link{Up: true})
		go v.initialRefresh(ctx, c)
		for e := range c.Events() { // closed when the service goes away
			v.app.Event.Emit(e.Name, e.Data) // json.RawMessage: forwarded to the frontend as is
			v.event(e.Name, e.Data)
		}
		v.mu.Lock()
		v.c = nil
		v.mu.Unlock()
		// Even a successful immediate redial needs a fresh session snapshot.
		v.setLink(v.downLink("SERVICE_NOT_RUNNING", time.Now()))
	}
}

// Retry a failed initial read once while this pipe is still open. Without a
// baseline, session events alone cannot tell us whether notifications are muted.
func (v *VPN) initialRefresh(ctx context.Context, c *ipc.Client) {
	v.refresh()
	if !v.Snapshot().synced {
		select {
		case <-ctx.Done():
			return
		case <-c.Done():
			return
		case <-time.After(2 * time.Second):
			v.refresh()
		}
	}
	v.checkRelease(ctx)
}

func (v *VPN) dial(ctx context.Context) (*ipc.Client, error) {
	return v.dialService(ctx, windows.ServicePID)
}

func (v *VPN) dialService(ctx context.Context, servicePID func() (uint32, error)) (*ipc.Client, error) {
	dctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	c, err := ipc.DialService(dctx, v.pipe, servicePID)
	if err != nil {
		return nil, err
	}
	var hello ipc.HelloResult
	if err := c.Call(dctx, "hello", ipc.HelloParams{ClientVersion: clientVersion}, &hello); err != nil {
		_ = c.Close()
		return nil, err
	}
	if v.release.download.verifyStartup(clientVersion, hello.ServiceVersion) {
		v.emitUpdateProgress()
	}
	return c, nil
}

func reason(err error) string {
	switch {
	case errors.Is(err, win.ERROR_FILE_NOT_FOUND), errors.Is(err, context.DeadlineExceeded):
		return "SERVICE_NOT_RUNNING"
	case errors.Is(err, win.ERROR_ACCESS_DENIED):
		return ipc.CodeInsufficientRights
	}
	return err.Error()
}

func (v *VPN) setLink(l Link) {
	if v.Snapshot().Link != l && v.app != nil {
		v.app.Event.Emit("service.link", l)
	}
	v.change(func(s *Snapshot) {
		s.Link = l
		if !l.Up {
			s.Operation.clear()
			s.synced = false
			v.pendingTraffic = nil
			s.Status.BytesUp, s.Status.BytesDown = 0, 0
			s.Status.TrafficMeta = session.TrafficMeta{}
		}
	})
}

// lang is the language of dialogs and notes, from the cached settings.
func (v *VPN) lang() string { return uiLang(v.Snapshot().Settings.Language) }

// Link reports whether the service is reachable.
func (v *VPN) Link() Link { return v.Snapshot().Link }

func (v *VPN) call(method string, params, result any) error {
	v.mu.Lock()
	c := v.c
	v.mu.Unlock()
	if c == nil {
		return errors.New("SERVICE_NOT_RUNNING: the Splitway service is not reachable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return c.Call(ctx, method, params, result)
}

// ListProfiles returns all profiles (no secrets).
func (v *VPN) ListProfiles() ([]ipc.ProfileInfo, error) {
	var ps []ipc.ProfileInfo
	return ps, v.call("profile.list", nil, &ps)
}

// ImportProfile imports file content or a pasted vpn:// or proxy share link.
func (v *VPN) ImportProfile(content, sourceName string) (profile.Profile, error) {
	var r ipc.ProfileResult
	err := v.call("profile.import", ipc.ProfileImportParams{Content: content, SourceName: sourceName}, &r)
	v.refreshProfiles()
	return r.Profile, err
}

// UpdateProfile renames a profile and sets its kill switch.
func (v *VPN) UpdateProfile(id, name string, killSwitch bool) (profile.Profile, error) {
	var r ipc.ProfileResult
	err := v.call("profile.update", ipc.ProfileUpdateParams{ID: id, Name: &name, KillSwitch: &killSwitch}, &r)
	v.refreshProfiles()
	return r.Profile, err
}

// SetFailover sets the backup profile of id ("" clears it, 003 US8).
func (v *VPN) SetFailover(id, failoverID string) (profile.Profile, error) {
	var r ipc.ProfileResult
	err := v.call("profile.update", ipc.ProfileUpdateParams{ID: id, FailoverProfileID: &failoverID}, &r)
	v.refreshProfiles()
	return r.Profile, err
}

// Latency measures every profile's server: round-trip time or no answer, within 5 s.
func (v *VPN) Latency() (map[string]session.Latency, error) {
	var r ipc.LatencyResult
	return r.Results, v.call("profile.latency", nil, &r)
}

// DeleteProfile removes a profile and its secrets.
func (v *VPN) DeleteProfile(id string) error {
	err := v.call("profile.delete", ipc.IDParams{ID: id}, nil)
	v.refreshProfiles()
	return err
}

// Connect starts a session; progress arrives as session.state events.
func (v *VPN) Connect(profileID string) error {
	if err := v.command("connect", "session.connect", ipc.ConnectParams{ProfileID: profileID}); err != nil {
		return err
	}
	if set, err := v.GetSettings(); err == nil { // the service recorded it as the last profile
		v.change(func(s *Snapshot) { s.Settings = set })
	}
	return nil
}

// Disconnect ends the session.
func (v *VPN) Disconnect() error { return v.command("disconnect", "session.disconnect", nil) }

// CancelReconnect stops reconnect attempts; the session ends Disconnected.
func (v *VPN) CancelReconnect() error { return v.command("cancel", "session.cancelReconnect", nil) }

// Status returns the current session.
func (v *VPN) Status() (session.Status, error) {
	var s session.Status
	return s, v.call("session.status", nil, &s)
}

// GetPolicy returns a routing policy.
func (v *VPN) GetPolicy(id string) (policy.Policy, error) {
	var p policy.Policy
	return p, v.call("policy.get", ipc.IDParams{ID: id}, &p)
}

// SavePolicy renames a policy or changes its type; a connected session that uses it reconnects
// when the type changed. The list stays the policy's own (004).
func (v *VPN) SavePolicy(p policy.Policy) (policy.Policy, error) {
	var out policy.Policy
	return out, v.call("policy.save", ipc.PolicySaveParams{ID: p.ID, Name: p.Name, Mode: p.Mode}, &out)
}

// GetRuleList returns a rule list.
func (v *VPN) GetRuleList(id string) (rules.List, error) {
	var l rules.List
	return l, v.call("rules.list.get", ipc.IDParams{ID: id}, &l)
}

// NormalizeRule previews a candidate with the same parser as the service.
// Invalid input is expected while typing and produces no suggestion.
func (v *VPN) NormalizeRule(candidate rules.Rule) *rules.Rule {
	rule, err := rules.Normalize(candidate)
	if err != nil {
		return nil
	}
	return &rule
}

// SaveRuleList stores a rule list; the service normalizes it and applies it live (FR-011).
func (v *VPN) SaveRuleList(l rules.List) (rules.List, error) {
	var out rules.List
	return out, v.call("rules.list.save", ipc.RuleListParams(l), &out)
}

// PickExecutable lets the user choose a program for an application rule; "" if cancelled.
func (v *VPN) PickExecutable() (string, error) {
	l := v.lang()
	return v.app.Dialog.OpenFile().SetTitle(tr(l, "dialog.chooseApp")).CanChooseFiles(true).
		AddFilter(tr(l, "dialog.programs"), "*.exe").PromptForSingleSelection()
}

// MissingPaths returns the paths that no longer exist, so the GUI can flag stale app rules.
func (v *VPN) MissingPaths(paths []string) []string {
	missing := []string{}
	for _, p := range paths {
		if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
			missing = append(missing, p)
		}
	}
	return missing
}

// StartService asks Windows to start the service. A service installed before the GUI had
// start rights needs the UAC prompt.
func (v *VPN) StartService() error {
	return v.startService(func() error {
		if err := windows.StartFromGUI(); !errors.Is(err, win.ERROR_ACCESS_DENIED) {
			return err
		}
		verb, _ := win.UTF16PtrFromString("runas")
		file, _ := win.UTF16PtrFromString("sc.exe")
		args, _ := win.UTF16PtrFromString("start Splitway")
		return win.ShellExecute(0, verb, file, args, nil, win.SW_HIDE)
	}, time.Now())
}

// ListPolicies returns every routing policy.
func (v *VPN) ListPolicies() ([]policy.Policy, error) {
	var ps []policy.Policy
	return ps, v.call("policy.list", nil, &ps)
}

// CreatePolicy adds a policy of type mode (blacklist or whitelist); the service creates its empty
// rule list, named like it (004 FR-002).
func (v *VPN) CreatePolicy(name string, mode rules.Mode) (policy.Policy, error) {
	return v.SavePolicy(policy.Policy{Name: name, Mode: mode})
}

// DeletePolicy deletes a policy and its rule list; the service refuses while profiles use it and
// names them.
func (v *VPN) DeletePolicy(id string) error {
	return v.call("policy.delete", ipc.IDParams{ID: id}, nil)
}

// SetProfilePolicy assigns a policy to a profile; "" clears it, which sends everything through
// the VPN. A connected profile reconnects with the change.
func (v *VPN) SetProfilePolicy(profileID, policyID string) (profile.Profile, error) {
	var r ipc.ProfileResult
	err := v.call("profile.update", ipc.ProfileUpdateParams{ID: profileID, PolicyID: &policyID}, &r)
	v.refreshProfiles()
	return r.Profile, err
}

// ListPresets returns the rule presets the service offers (US5).
func (v *VPN) ListPresets() ([]ipc.PresetInfo, error) {
	var ps []ipc.PresetInfo
	return ps, v.call("rules.presets.list", nil, &ps)
}

// PendingPresetPolicies returns only local changes that still need confirmation.
func (v *VPN) PendingPresetPolicies() (map[string]ipc.PresetBatchPreview, error) {
	var pending map[string]ipc.PresetBatchPreview
	return pending, v.call("rules.presets.pending", nil, &pending)
}

func (v *VPN) PreviewPresetPolicies(presetID string) (ipc.PresetBatchPreview, error) {
	var preview ipc.PresetBatchPreview
	return preview, v.call("rules.presets.previewAll", ipc.PresetBatchParams{PresetID: presetID}, &preview)
}

func (v *VPN) ConfirmPresetPolicies(presetID, revision string) error {
	return v.call("rules.presets.applyAll", ipc.PresetBatchParams{PresetID: presetID, Revision: revision}, nil)
}

// PreviewPreset computes the effects on a single policy without writing it.
func (v *VPN) PreviewPreset(listID, presetID string) (ipc.PresetPreview, error) {
	var preview ipc.PresetPreview
	return preview, v.call("rules.presets.preview", ipc.PresetApplyParams{ListID: listID, PresetID: presetID}, &preview)
}

// ConfirmPreset applies an update if its preview still matches.
func (v *VPN) ConfirmPreset(listID, presetID, revision string) (ipc.PresetApplyResult, error) {
	var result ipc.PresetApplyResult
	if revision == "" {
		return result, errors.New("a preset preview is required")
	}
	return result, v.call("rules.presets.apply", ipc.PresetApplyParams{ListID: listID, PresetID: presetID, Revision: revision}, &result)
}

func (v *VPN) ApplyPreset(listID, presetID string) (ipc.PresetApplyResult, error) {
	var r ipc.PresetApplyResult
	return r, v.call("rules.presets.apply", ipc.PresetApplyParams{ListID: listID, PresetID: presetID}, &r)
}

// ImportRules adds (mode "append") or replaces (mode "replace") a list's rules from text.
func (v *VPN) ImportRules(listID, content, mode, version string) (rules.ImportResult, error) {
	var r rules.ImportResult
	return r, v.call("rules.import", ipc.RulesImportParams{ListID: listID, Content: content, Mode: mode, Version: &version}, &r)
}

// ExportRules returns a list as text.
func (v *VPN) ExportRules(listID string) (string, error) {
	var r ipc.ExportResult
	return r.Content, v.call("rules.export", ipc.RulesExportParams{ListID: listID}, &r)
}

// Explain tells whether a domain, IP, or application would use the VPN under a profile, and why.
func (v *VPN) Explain(profileID, kind, value string) (policy.Explanation, error) {
	var e policy.Explanation
	return e, v.call("rules.explain", ipc.RulesExplainParams{ProfileID: profileID, Target: ipc.ExplainTarget{Kind: kind, Value: value}}, &e)
}

// OpenTextFile lets the user pick a rule list file and returns its content; "" if cancelled.
func (v *VPN) OpenTextFile() (string, error) {
	l := v.lang()
	path, err := v.app.Dialog.OpenFile().SetTitle(tr(l, "dialog.importRules")).CanChooseFiles(true).
		AddFilter(tr(l, "dialog.textFiles"), "*.txt").AddFilter(tr(l, "dialog.allFiles"), "*.*").PromptForSingleSelection()
	if err != nil || path == "" {
		return "", err
	}
	b, err := os.ReadFile(path) // #nosec G304 -- a file the user picked, read with the user's rights
	return string(b), err
}

// SaveTextFile asks where to save content; false if cancelled.
func (v *VPN) SaveTextFile(content, filename string) (bool, error) {
	path, err := v.app.Dialog.SaveFile().SetFilename(filename).AddFilter(tr(v.lang(), "dialog.textFiles"), "*.txt").PromptForSingleSelection()
	if err != nil || path == "" {
		return false, err
	}
	return true, os.WriteFile(path, []byte(content), 0o600)
}

// PolicyFileExport is a prepared export that the UI can confirm before saving.
type PolicyFileExport struct {
	Content     string `json:"content"`
	OmittedApps int    `json:"omittedApps"`
}

// PreparePolicyExport retrieves a portable policy and the count of omitted app rules.
func (v *VPN) PreparePolicyExport(id string) (PolicyFileExport, error) {
	var out policy.ShareExport
	if err := v.call("policy.export", ipc.IDParams{ID: id}, &out); err != nil {
		return PolicyFileExport{}, err
	}
	return PolicyFileExport{Content: string(out.Document), OmittedApps: out.OmittedApps}, nil
}

// ImportPolicyFile opens a user-selected policy file. A nil policy means cancellation.
func (v *VPN) ImportPolicyFile() (*policy.Policy, error) {
	lang := v.lang()
	path, err := v.app.Dialog.OpenFile().SetTitle(tr(lang, "dialog.importPolicy")).CanChooseFiles(true).
		AddFilter(tr(lang, "dialog.policyFiles"), "*.splitway-policy").PromptForSingleSelection()
	if err != nil || path == "" {
		return nil, err
	}
	f, err := os.Open(path) // #nosec G304 -- selected in the unprivileged GUI
	if err != nil {
		return nil, err
	}
	defer f.Close()
	content, err := io.ReadAll(io.LimitReader(f, policy.MaxShareBytes+1))
	if err != nil {
		return nil, err
	}
	if len(content) > policy.MaxShareBytes {
		return nil, errors.New(tr(lang, "dialog.policyTooLarge"))
	}
	if !utf8.Valid(content) || !json.Valid(content) {
		return nil, errors.New(tr(lang, "dialog.policyInvalid"))
	}
	var imported policy.Policy
	if err := v.call("policy.import", ipc.PolicyImportParams{Document: content}, &imported); err != nil {
		return nil, err
	}
	return &imported, nil
}

// SavePolicyFile writes a prepared export using a native save dialog.
func (v *VPN) SavePolicyFile(name, content string) (bool, error) {
	lang := v.lang()
	path, err := v.app.Dialog.SaveFile().SetFilename(policyFilename(name)).
		AddFilter(tr(lang, "dialog.policyFiles"), "*.splitway-policy").PromptForSingleSelection()
	if err != nil || path == "" {
		return false, err
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return false, err
	}
	return true, nil
}

func policyFilename(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	// The prefix also avoids Windows device names (for example CON and NUL).
	return "SplitWay - " + strings.Trim(name, " .") + ".splitway-policy"
}

// ExportBackup has the service seal a backup under password and asks where to save it; false
// if cancelled. The file content (encrypted) never reaches the frontend.
func (v *VPN) ExportBackup(password string) (bool, error) {
	var r ipc.BackupExportResult
	if err := v.call("backup.export", ipc.BackupExportParams{Password: password}, &r); err != nil {
		var denied *ipc.Error
		if errors.As(err, &denied) && denied.Code == ipc.CodeInsufficientRights {
			return false, fmt.Errorf("BACKUP_ADMIN_REQUIRED: %s", denied.Message)
		}
		return false, err
	}
	l := v.lang()
	path, err := v.app.Dialog.SaveFile().SetFilename("backup.splitway-backup").
		AddFilter(tr(l, "dialog.backupFiles"), "*.splitway-backup").PromptForSingleSelection()
	if err != nil || path == "" {
		return false, err
	}
	return true, os.WriteFile(path, []byte(r.Content), 0o600)
}

// PickBackup lets the user choose a backup file for ImportBackup and returns its name; "" if
// cancelled.
func (v *VPN) PickBackup() (string, error) {
	l := v.lang()
	// *.cvpnbackup: backups made under the old name CustomVPNClient (same format).
	path, err := v.app.Dialog.OpenFile().SetTitle(tr(l, "dialog.openBackup")).CanChooseFiles(true).
		AddFilter(tr(l, "dialog.backupFiles"), "*.splitway-backup;*.cvpnbackup").AddFilter(tr(l, "dialog.allFiles"), "*.*").PromptForSingleSelection()
	if err != nil || path == "" {
		return "", err
	}
	v.mu.Lock()
	v.backupPath = path
	v.mu.Unlock()
	return filepath.Base(path), nil
}

// ImportBackup restores the picked backup file ("merge" or "replace").
func (v *VPN) ImportBackup(password, mode string) (backup.Counts, error) {
	v.mu.Lock()
	path := v.backupPath
	v.mu.Unlock()
	var n backup.Counts
	if path == "" {
		return n, errors.New("choose a backup file first")
	}
	if fi, err := os.Stat(path); err != nil {
		return n, err
	} else if fi.Size() > ipc.MaxBackupSize {
		return n, fmt.Errorf("%s: the file is larger than 6 MiB", ipc.CodeBackupTooLarge)
	}
	b, err := os.ReadFile(path) // #nosec G304 -- a file the user picked, read with the user's rights
	if err != nil {
		return n, err
	}
	err = v.call("backup.import", ipc.BackupImportParams{Content: string(b), Password: password, Mode: backup.Mode(mode)}, &n)
	go v.refresh()
	return n, err
}

// Subscriptions returns the subscriptions (003 US11; never their URLs).
func (v *VPN) Subscriptions() ([]subscription.Subscription, error) {
	var subs []subscription.Subscription
	return subs, v.call("subscription.list", nil, &subs)
}

// AddSubscription adds a subscription by its https URL and fetches it (up to 15 s).
func (v *VPN) AddSubscription(url string) (subscription.Subscription, error) {
	var r ipc.SubscriptionResult
	return r.Subscription, v.call("subscription.add", ipc.SubscriptionAddParams{URL: url}, &r)
}

// RefreshSubscription fetches a subscription now.
func (v *VPN) RefreshSubscription(id string) (subscription.Subscription, error) {
	var r ipc.SubscriptionResult
	return r.Subscription, v.call("subscription.refresh", ipc.IDParams{ID: id}, &r)
}

// ConfirmSubscriptionTLS retries only the TLS change the user just reviewed.
func (v *VPN) ConfirmSubscriptionTLS(id, revision string) (subscription.Subscription, error) {
	var r ipc.SubscriptionResult
	return r.Subscription, v.call("subscription.refresh", ipc.SubscriptionRefreshParams{ID: id, TLSRevision: revision}, &r)
}

// DeleteSubscription removes a subscription; deleteProfiles also deletes its profiles (except
// the connected one), otherwise they stay as ordinary profiles.
func (v *VPN) DeleteSubscription(id string, deleteProfiles bool) error {
	return v.call("subscription.delete", ipc.SubscriptionDeleteParams{ID: id, DeleteProfiles: deleteProfiles}, nil)
}

// GetSettings returns the global settings.
func (v *VPN) GetSettings() (store.Settings, error) {
	var s store.Settings
	return s, v.call("settings.get", nil, &s)
}

// SetSettings changes the fields present in change.
func (v *VPN) SetSettings(change ipc.SettingsParams) (store.Settings, error) {
	var set store.Settings
	if err := v.call("settings.set", change, &set); err != nil {
		return set, err
	}
	if change.PresetUpdates != nil && !set.PresetUpdates {
		v.presetUpdates.stop()
	}
	v.change(func(s *Snapshot) { s.Settings = set })
	return set, nil
}

// ExportLogs returns the redacted service logs.
func (v *VPN) ExportLogs() (string, error) {
	var r ipc.LogsExportResult
	return r.Content, v.call("logs.export", nil, &r)
}
