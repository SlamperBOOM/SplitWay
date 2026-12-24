//go:build (linux && !android) || darwin

package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"splitway/internal/ipc"
	"splitway/internal/subscription"
	"strings"
	"time"

	"splitway/internal/platform/linux"
	"splitway/internal/policy"
	"splitway/internal/profile"
	"splitway/internal/rules"
	"splitway/internal/store"
)

// Profile is the public WebView projection. It excludes credentials and protocol options.
type Profile struct {
	ID                string           `json:"id"`
	Name              string           `json:"name"`
	Protocol          profile.Protocol `json:"protocol"`
	Server            string           `json:"server"`
	PolicyID          string           `json:"policyId"`
	KillSwitch        bool             `json:"killSwitch"`
	FailoverProfileID string           `json:"failoverProfileId,omitempty"`
	SubscriptionID    string           `json:"subscriptionId,omitempty"`
	CreatedAt         time.Time        `json:"createdAt"`
	UpdatedAt         time.Time        `json:"updatedAt"`
}

type vault interface {
	put(id, raw string) error
	get(id string) (string, error)
	remove(id string) error
}

type secretService struct {
	run func(context.Context, string, ...string) ([]byte, error)
}

var errSecret = errors.New("LINUX_SECRET: Unlock the desktop keyring and try again")
var profileIDPattern = regexp.MustCompile(`^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)

func runSecretTool(ctx context.Context, input string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/secret-tool", args...) // #nosec G204 -- fixed operation and app attributes. Secrets are sent over stdin.
	cmd.Stdin = strings.NewReader(input)
	output, err := cmd.Output()
	// CommandContext reports a killed child as ExitError. Preserve an
	// ordinary non-zero exit, including a refused keyring unlock.
	if err != nil && ctx.Err() != nil && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == -1 {
		return nil, ctx.Err()
	}
	return output, err
}

func (s secretService) command(id, input string, args ...string) (string, error) {
	if !profileIDPattern.MatchString(id) {
		return "", errSecret
	}
	run := s.run
	if run == nil {
		run = runSecretTool
	}
	args = append(args, "application", "splitway", "profile", id)
	for attempt := 0; ; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		deadline, _ := ctx.Deadline()
		output, err := run(ctx, input, args...)
		// If the desktop was paused across the deadline, CommandContext
		// can kill a healthy lookup on resume. Re-read once, without
		// caching the key or replaying writes, denials or normal timeouts.
		late := ctx.Err() == context.DeadlineExceeded && time.Since(deadline) >= linux.Handshake
		cancel()
		if err == nil {
			return strings.TrimSpace(string(output)), nil
		}
		if attempt != 0 || args[0] != "lookup" || !late || !errors.Is(err, context.DeadlineExceeded) {
			return "", errSecret
		}
	}
}

func (s secretService) put(id, raw string) error {
	_, err := s.command(id, raw, "store", "--label=SplitWay VPN")
	return err
}

func (s secretService) get(id string) (string, error) {
	return s.command(id, "", "lookup")
}

func (s secretService) remove(id string) error {
	_, err := s.command(id, "", "clear")
	return err
}

// All private storage belongs to the desktop user. The system service knows
// only about the validated profile used for the current connection.
type library struct {
	data          *store.Store
	vault         vault
	policies      *policy.Repo
	settings      *store.SettingsRepo
	profiles      *profile.Repo
	secrets       *store.Secrets
	subscriptions *subscription.Service
	local         *ipc.Router
	initialized   bool
}

func newLibrary(dir string) *library {
	data := store.New(dir)
	l := &library{data: data, vault: secretService{}, settings: &store.SettingsRepo{Store: data}, local: ipc.NewRouter()}
	data.DocumentKey = func(name string) store.Protector {
		if name == "profiles" || name == "subscriptions" {
			return &documentKey{desktopKey: desktopKey{l, name}}
		}
		return nil
	}
	l.secrets = &store.Secrets{Dir: filepath.Join(dir, "secrets"), P: desktopKey{l, "credential"}}
	l.policies = &policy.Repo{Store: data, InUse: l.inUse}
	l.profiles = &profile.Repo{Store: data, Secrets: l.secrets, PolicyExists: func(id string) bool { _, err := l.policies.Get(id); return err == nil }}
	l.subscriptions = &subscription.Service{Store: data, Secrets: l.secrets, Profiles: l.profiles, Accept: linux.SupportedTransport}
	ipc.RegisterSettings(l.local, l.settings, l.autostart, func(bool) error { return nil })
	return l
}

func (l *library) GetSettings() (store.Settings, error) { return l.settings.Get() }
func (l *library) SetSettings(p ipc.SettingsParams) (store.Settings, error) {
	return invoke[store.Settings](context.Background(), l.local, "settings.set", p)
}

func showProfile(p profile.Profile) Profile {
	return Profile{ID: p.ID, Name: p.Name, Protocol: p.Protocol, Server: p.Server(), PolicyID: p.PolicyID, KillSwitch: p.KillSwitch, FailoverProfileID: p.FailoverProfileID, SubscriptionID: p.SubscriptionID, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}
}

func (l *library) ListProfiles() ([]Profile, error) {
	if err := l.open(); err != nil {
		return nil, err
	}
	ps, err := l.profiles.List()
	if err != nil {
		return nil, libraryError(err)
	}
	out := make([]Profile, len(ps))
	for i, p := range ps {
		out[i] = showProfile(p)
	}
	return out, nil
}
func (l *library) lookup(id string) ([]Profile, int, error) {
	ps, err := l.ListProfiles()
	if err != nil {
		return nil, -1, err
	}
	i := slices.IndexFunc(ps, func(p Profile) bool { return p.ID == id })
	if i < 0 || !profileIDPattern.MatchString(id) {
		return nil, -1, profile.ErrNotFound
	}
	return ps, i, nil
}

func validDisplayName(name string) bool {
	return profile.ValidateName(name) == nil && !strings.Contains(name, "://") && !strings.ContainsAny(name, "\r\n\x00")
}

func nameFor(p profile.Profile, values map[string]string) (string, error) {
	name := p.Name
	if !validDisplayName(name) {
		name = ""
	}
	for _, value := range values {
		if len(value) < 6 {
			continue
		}
		secret := strings.ToLower(value)
		if strings.Contains(strings.ToLower(p.Server()), secret) {
			return "", errors.New("PROFILE_INVALID: Invalid server name")
		}
		if strings.Contains(strings.ToLower(name), secret) {
			name = ""
		}
	}
	if name == "" {
		name = map[profile.Protocol]string{profile.AmneziaWG: "AmneziaWG", profile.OpenVPN: "OpenVPN", profile.VLESS: "VLESS", profile.VMess: "VMess", profile.Trojan: "Trojan", profile.Shadowsocks: "Shadowsocks", profile.Hysteria2: "Hysteria2"}[p.Protocol]
	}
	return name, nil
}

func (l *library) ImportProfile(content, sourceName string) (Profile, error) {
	p, values, err := linux.ParseProfile(content, sourceName)
	if err != nil {
		return Profile{}, err
	}
	name, err := nameFor(p, values)
	if err != nil {
		return Profile{}, err
	}
	if err = l.open(); err != nil {
		return Profile{}, err
	}
	saved, err := l.profiles.ImportNamed(content, sourceName, name)
	return showProfile(saved), libraryError(err)
}

func libraryError(err error) error {
	switch {
	case errors.Is(err, errSecret):
		return errSecret
	case errors.Is(err, profile.ErrDuplicateName):
		return fmt.Errorf("PROFILE_DUPLICATE_NAME: %w", profile.ErrDuplicateName)
	default:
		return err
	}
}
func (l *library) modify(id string, u profile.Update) (Profile, error) {
	if err := l.open(); err != nil {
		return Profile{}, err
	}
	saved, err := l.profiles.Update(id, u)
	return showProfile(saved), libraryError(err)
}
func (l *library) UpdateProfile(id, name string, killSwitch bool) (Profile, error) {
	name = strings.TrimSpace(name)
	if !validDisplayName(name) {
		return Profile{}, errors.New("BAD_REQUEST: Expected a display name")
	}
	return l.modify(id, profile.Update{Name: &name, KillSwitch: &killSwitch})
}
func (l *library) DeleteProfile(id string) error {
	if err := l.open(); err != nil {
		return err
	}
	return libraryError(l.profiles.Delete(id))
}

func (l *library) connection(id string) (string, rules.Mode, []rules.Rule, error) {
	req, err := l.connectRequest(id)
	return req.Link, req.Mode, req.Rules, err
}

func (l *library) profileText(p profile.Profile) (string, error) {
	var values map[string]string
	if p.SecretRef != "" {
		var err error
		if values, err = l.secrets.Get(p.SecretRef); err != nil {
			return "", errSecret
		}
	}
	return linux.RenderProfile(p, values)
}
func (l *library) connectRequest(id string) (linux.Request, error) {
	if err := l.open(); err != nil {
		return linux.Request{}, err
	}
	p, err := l.profiles.Get(id)
	if err != nil {
		return linux.Request{}, libraryError(err)
	}
	pol, entries, err := l.routes(p.PolicyID)
	if err != nil {
		return linux.Request{}, err
	}
	raw, err := l.profileText(p)
	if err != nil {
		return linux.Request{}, err
	}
	parsed, _, err := linux.ParseProfile(raw, "")
	if err != nil || parsed.Protocol != p.Protocol || parsed.Server() != p.Server() {
		return linux.Request{}, errors.New("PROFILE_INVALID: Inconsistent stored profile")
	}
	for i := range entries {
		entries[i].Comment = ""
		entries[i].Source = ""
	}
	return linux.Request{Action: "connect", Link: raw, Mode: pol.Mode, Rules: entries, KillSwitch: p.KillSwitch, Stats: true, LAN: true}, nil
}
