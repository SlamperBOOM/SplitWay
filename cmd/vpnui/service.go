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
)

const clientVersion = "0.1.0-dev"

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

	mu   sync.Mutex
	c    *ipc.Client
	link Link
}

// ServiceStartup keeps a pipe connection open in the background.
func (v *VPN) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	v.app = application.Get()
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
		for e := range c.Events() { // closed when the service goes away
			v.app.Event.Emit(e.Name, e.Data) // json.RawMessage: forwarded to the frontend as is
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
