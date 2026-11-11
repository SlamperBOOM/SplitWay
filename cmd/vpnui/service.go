package main

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	win "golang.org/x/sys/windows"

	"customvpnclient/internal/ipc"
	"customvpnclient/internal/profile"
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

// Status returns the current session.
func (v *VPN) Status() (session.Status, error) {
	var s session.Status
	return s, v.call("session.status", nil, &s)
}

// StartService asks Windows to start the service; the UAC prompt grants the rights the GUI
// does not have.
func (v *VPN) StartService() error {
	verb, _ := win.UTF16PtrFromString("runas")
	file, _ := win.UTF16PtrFromString("sc.exe")
	args, _ := win.UTF16PtrFromString("start CustomVPNClient")
	return win.ShellExecute(0, verb, file, args, nil, win.SW_HIDE)
}
