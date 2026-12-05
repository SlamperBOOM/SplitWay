package main

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	win "golang.org/x/sys/windows"

	"customvpnclient/internal/ipc"
	"customvpnclient/internal/policy"
	"customvpnclient/internal/profile"
	"customvpnclient/internal/rules"
	"customvpnclient/internal/session"
	"customvpnclient/internal/store"
)

// clientVersion is stamped by installer/build.ps1 (-X main.clientVersion).
var clientVersion = "0.1.0-dev"

// Link describes the GUI's connection to the privileged service.
type Link struct {
	Up     bool   `json:"up"`
	Reason string `json:"reason,omitempty"` // SERVICE_NOT_RUNNING, INSUFFICIENT_RIGHTS, or a message
}

// VPN is the Wails service the frontend calls as main.VPN.<Method>. It holds no secrets and
// does nothing privileged: every action is a typed request to vpnsvc (Constitution V).
type VPN struct {
	app  *application.App
	pipe string
	tray *application.SystemTray // set by main before Run

	trayCh chan traySignal

	mu   sync.Mutex
	c    *ipc.Client
	link Link
}

// ServiceStartup keeps a pipe connection open in the background.
func (v *VPN) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	v.app = application.Get()
	v.trayCh = make(chan traySignal, 1)
	go v.trayLoop(ctx)
	go v.loop(ctx)
	return nil
}

func (v *VPN) loop(ctx context.Context) {
	for ctx.Err() == nil {
		c, err := v.dial(ctx)
		if err != nil {
			v.setLink(Link{Reason: reason(err)})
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
		v.setTray(traySignal{})     // ask for the current state
		for e := range c.Events() { // closed when the service goes away
			v.app.Event.Emit(e.Name, e.Data) // json.RawMessage: forwarded to the frontend as is
			v.trayEvent(e.Name, e.Data)
		}
		v.mu.Lock()
		v.c = nil
		v.mu.Unlock()
	}
}

func (v *VPN) dial(ctx context.Context) (*ipc.Client, error) {
	dctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	c, err := ipc.Dial(dctx, v.pipe)
	if err != nil {
		return nil, err
	}
	var hello ipc.HelloResult
	if err := c.Call(dctx, "hello", ipc.HelloParams{ClientVersion: clientVersion}, &hello); err != nil {
		_ = c.Close()
		return nil, err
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
	v.mu.Lock()
	changed := l != v.link
	v.link = l
	v.mu.Unlock()
	if changed {
		v.app.Event.Emit("service.link", l)
		if !l.Up {
			v.setTray(traySignal{down: true})
		}
	}
}

// Link reports whether the service is reachable.
func (v *VPN) Link() Link {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.link
}

func (v *VPN) call(method string, params, result any) error {
	v.mu.Lock()
	c := v.c
	v.mu.Unlock()
	if c == nil {
		return errors.New("SERVICE_NOT_RUNNING: the CustomVPNClient service is not reachable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return c.Call(ctx, method, params, result)
}

// ListProfiles returns all profiles (no secrets).
func (v *VPN) ListProfiles() ([]profile.Profile, error) {
	var ps []profile.Profile
	return ps, v.call("profile.list", nil, &ps)
}

// ImportProfile imports file content or a pasted vpn:// link.
func (v *VPN) ImportProfile(content, sourceName string) (profile.Profile, error) {
	var r ipc.ProfileResult
	err := v.call("profile.import", ipc.ProfileImportParams{Content: content, SourceName: sourceName}, &r)
	return r.Profile, err
}

// UpdateProfile renames a profile and sets its kill switch.
func (v *VPN) UpdateProfile(id, name string, killSwitch bool) (profile.Profile, error) {
	var r ipc.ProfileResult
	err := v.call("profile.update", ipc.ProfileUpdateParams{ID: id, Name: &name, KillSwitch: &killSwitch}, &r)
	return r.Profile, err
}

// DeleteProfile removes a profile and its secrets.
func (v *VPN) DeleteProfile(id string) error {
	return v.call("profile.delete", ipc.IDParams{ID: id}, nil)
}

// Connect starts a session; progress arrives as session.state events.
func (v *VPN) Connect(profileID string) error {
	return v.call("session.connect", ipc.ConnectParams{ProfileID: profileID}, nil)
}

// Disconnect ends the session.
func (v *VPN) Disconnect() error { return v.call("session.disconnect", nil, nil) }

// CancelReconnect stops reconnect attempts; the session ends Disconnected.
func (v *VPN) CancelReconnect() error { return v.call("session.cancelReconnect", nil, nil) }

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

// SavePolicy stores a policy; a connected session reconnects if its mode or local-network
// setting changed.
func (v *VPN) SavePolicy(p policy.Policy) (policy.Policy, error) {
	var out policy.Policy
	return out, v.call("policy.save", p, &out)
}

// GetRuleList returns a rule list.
func (v *VPN) GetRuleList(id string) (rules.List, error) {
	var l rules.List
	return l, v.call("rules.list.get", ipc.IDParams{ID: id}, &l)
}

// SaveRuleList stores a rule list; the service normalizes it and applies it live (FR-011).
func (v *VPN) SaveRuleList(l rules.List) (rules.List, error) {
	var out rules.List
	return out, v.call("rules.list.save", ipc.RuleListParams(l), &out)
}

// PickExecutable lets the user choose a program for an application rule; "" if cancelled.
func (v *VPN) PickExecutable() (string, error) {
	return v.app.Dialog.OpenFile().SetTitle("Choose an application").CanChooseFiles(true).
		AddFilter("Programs (*.exe)", "*.exe").PromptForSingleSelection()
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

// StartService asks Windows to start the service; the UAC prompt grants the rights the GUI
// does not have.
func (v *VPN) StartService() error {
	verb, _ := win.UTF16PtrFromString("runas")
	file, _ := win.UTF16PtrFromString("sc.exe")
	args, _ := win.UTF16PtrFromString("start CustomVPNClient")
	return win.ShellExecute(0, verb, file, args, nil, win.SW_HIDE)
}

// ListPolicies returns every routing policy.
func (v *VPN) ListPolicies() ([]policy.Policy, error) {
	var ps []policy.Policy
	return ps, v.call("policy.list", nil, &ps)
}

// CreatePolicy adds a policy in mode off. With shareFrom set it reuses that policy's two rule
// lists (edits then apply to both); otherwise it gets two new empty lists.
func (v *VPN) CreatePolicy(name, shareFrom string) (policy.Policy, error) {
	p := policy.Policy{Name: name, Mode: rules.Off}
	if shareFrom != "" {
		from, err := v.GetPolicy(shareFrom)
		if err != nil {
			return p, err
		}
		p.BlacklistListID, p.WhitelistListID = from.BlacklistListID, from.WhitelistListID
	} else {
		for _, l := range []struct {
			id   *string
			name string
		}{{&p.BlacklistListID, name + " blacklist"}, {&p.WhitelistListID, name + " whitelist"}} {
			created, err := v.SaveRuleList(rules.List{Name: l.name, Rules: []rules.Rule{}})
			if err != nil {
				return p, err
			}
			*l.id = created.ID
		}
	}
	return v.SavePolicy(p)
}

// SetProfilePolicy assigns a policy to a profile; a connected profile reconnects with it.
func (v *VPN) SetProfilePolicy(profileID, policyID string) (profile.Profile, error) {
	var r ipc.ProfileResult
	err := v.call("profile.update", ipc.ProfileUpdateParams{ID: profileID, PolicyID: &policyID}, &r)
	return r.Profile, err
}

// ImportRules adds (mode "append") or replaces (mode "replace") a list's rules from text.
func (v *VPN) ImportRules(listID, content, mode string) (rules.ImportResult, error) {
	var r rules.ImportResult
	return r, v.call("rules.import", ipc.RulesImportParams{ListID: listID, Content: content, Mode: mode}, &r)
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
	path, err := v.app.Dialog.OpenFile().SetTitle("Import rules").CanChooseFiles(true).
		AddFilter("Text files (*.txt)", "*.txt").AddFilter("All files", "*.*").PromptForSingleSelection()
	if err != nil || path == "" {
		return "", err
	}
	b, err := os.ReadFile(path) // #nosec G304 -- a file the user picked, read with the user's rights
	return string(b), err
}

// SaveTextFile asks where to save content; false if cancelled.
func (v *VPN) SaveTextFile(content, filename string) (bool, error) {
	path, err := v.app.Dialog.SaveFile().SetFilename(filename).AddFilter("Text files (*.txt)", "*.txt").PromptForSingleSelection()
	if err != nil || path == "" {
		return false, err
	}
	return true, os.WriteFile(path, []byte(content), 0o600)
}

// GetSettings returns the global settings.
func (v *VPN) GetSettings() (store.Settings, error) {
	var s store.Settings
	return s, v.call("settings.get", nil, &s)
}

// SetSettings changes the fields present in change.
func (v *VPN) SetSettings(change ipc.SettingsParams) (store.Settings, error) {
	var s store.Settings
	return s, v.call("settings.set", change, &s)
}

// ExportLogs returns the redacted service logs.
func (v *VPN) ExportLogs() (string, error) {
	var r ipc.LogsExportResult
	return r.Content, v.call("logs.export", nil, &r)
}
