package profile

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"splitway/internal/store"
)

// MaxImportSize is the largest accepted import (contracts/profile-import.md).
const MaxImportSize = 1 << 20

// InvalidError is a specific, user-facing validation error (IPC code PROFILE_INVALID).
// Messages never contain secret values.
type InvalidError struct{ Msg string }

func (e *InvalidError) Error() string { return e.Msg }

func invalid(format string, args ...any) error {
	return &InvalidError{Msg: fmt.Sprintf(format, args...)}
}

func lineErr(n int, format string, args ...any) error {
	return &InvalidError{Msg: fmt.Sprintf("line %d: ", n) + fmt.Sprintf(format, args...)}
}

// errorf builds a field error that callers wrap with a line number.
func errorf(format string, args ...any) error { return fmt.Errorf(format, args...) }

// Parsed is the result of parsing imported content: settings and secrets kept apart.
type Parsed struct {
	Protocol Protocol
	Name     string
	Settings any // AWGSettings, OpenVPNSettings or ProxySettings
	Secrets  map[string]string
}

// unsupportedSchemes are share links of protocols sing-box could run but this client does not.
var unsupportedSchemes = []string{"ssr://", "hysteria://", "tuic://"}

var proxySchemes = []string{"vless://", "vmess://", "trojan://", "ss://", "hysteria2://", "hy2://"}

// Parse detects the format of content, validates it, and splits secrets from settings. It is
// pure; nothing is stored.
func Parse(content, sourceName string) (Parsed, error) {
	if len(content) > MaxImportSize {
		return Parsed{}, invalid("profile exceeds 1 MiB")
	}
	if !utf8.ValidString(content) {
		return Parsed{}, invalid("profile is not valid UTF-8 text")
	}
	content = strings.TrimPrefix(strings.ReplaceAll(content, "\r\n", "\n"), "\xef\xbb\xbf") // strip BOM
	trimmed := strings.ToLower(strings.TrimSpace(content))
	for _, s := range unsupportedSchemes {
		if strings.HasPrefix(trimmed, s) {
			return Parsed{}, invalid("%s: protocol not supported in this version", strings.TrimSuffix(s, "://"))
		}
	}
	for _, s := range proxySchemes {
		if strings.HasPrefix(trimmed, s) {
			return parseShareLink(content, sourceName)
		}
	}
	var p Parsed
	var err error
	if strings.HasPrefix(trimmed, "vpn://") {
		var s AWGSettings
		var desc string
		s, p.Secrets, desc, err = parseAmnezia(content)
		if err != nil {
			return Parsed{}, err
		}
		p.Protocol, p.Settings = AmneziaWG, s
		p.Name = nameFrom(desc, AmneziaWG)
		if desc == "" {
			p.Name = nameFrom(sourceName, AmneziaWG)
		}
		return p, nil
	}
	switch detect(content) {
	case AmneziaWG:
		var s AWGSettings
		s, p.Secrets, err = parseAWG(content)
		p.Protocol, p.Settings = AmneziaWG, s
	case OpenVPN:
		var s OpenVPNSettings
		s, p.Secrets, err = parseOpenVPN(content)
		p.Protocol, p.Settings = OpenVPN, s
	default:
		return Parsed{}, invalid("unrecognized profile format: expected an AmneziaWG/WireGuard .conf, an Amnezia vpn:// export, or an OpenVPN .ovpn")
	}
	if err != nil {
		return Parsed{}, err
	}
	p.Name = nameFrom(sourceName, p.Protocol)
	return p, nil
}

func detect(content string) Protocol {
	for _, raw := range strings.Split(content, "\n") {
		l := strings.ToLower(strings.TrimSpace(raw))
		switch {
		case l == "" || l[0] == '#' || l[0] == ';':
			continue
		case l == "[interface]" || l == "[peer]":
			return AmneziaWG
		case l == "client" || l == "<ca>" || strings.HasPrefix(l, "remote ") || strings.HasPrefix(l, "dev ") || strings.HasPrefix(l, "proto "):
			return OpenVPN
		}
	}
	return ""
}

var protocolNames = map[Protocol]string{AmneziaWG: "AmneziaWG", OpenVPN: "OpenVPN", VLESS: "VLESS",
	VMess: "VMess", Trojan: "Trojan", Shadowsocks: "Shadowsocks", Hysteria2: "Hysteria2"}

func nameFrom(sourceName string, proto Protocol) string {
	n := strings.TrimSpace(strings.TrimSuffix(filepath.Base(sourceName), filepath.Ext(sourceName)))
	if n == "" || n == "." {
		n = protocolNames[proto]
	}
	if r := []rune(n); len(r) > 64 {
		n = string(r[:64])
	}
	return n
}

// ValidateName checks the data-model rule: 1-64 characters.
func ValidateName(n string) error {
	if c := utf8.RuneCountInString(strings.TrimSpace(n)); c < 1 || c > 64 {
		return invalid("name must be 1-64 characters")
	}
	return nil
}

// Repository errors.
var (
	ErrNotFound      = errors.New("profile not found")
	ErrDuplicateName = errors.New("a profile with this name already exists")
)

const profilesDoc, profilesVersion = "profiles", 1

// Repo persists profiles in the store and their secrets in the DPAPI secret store.
type Repo struct {
	Store   *store.Store
	Secrets *store.Secrets

	// PolicyExists reports whether a policy ID exists, checked when a profile is assigned one;
	// nil skips the check.
	PolicyExists func(id string) bool
	Now          func() time.Time

	mu sync.Mutex
}

func (r *Repo) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now().UTC()
}

func (r *Repo) load() ([]Profile, error) {
	var ps []Profile
	_, err := r.Store.Load(profilesDoc, profilesVersion, &ps)
	return ps, err
}

// List returns all profiles (they never contain secrets).
func (r *Repo) List() ([]Profile, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.load()
}

// Get returns one profile.
func (r *Repo) Get(id string) (Profile, error) {
	ps, err := r.List()
	if err != nil {
		return Profile{}, err
	}
	for _, p := range ps {
		if p.ID == id {
			return p, nil
		}
	}
	return Profile{}, ErrNotFound
}

// Import parses content and stores the profile. On any error nothing is stored (FR-002).
func (r *Repo) Import(content, sourceName string) (Profile, error) {
	parsed, err := Parse(content, sourceName)
	if err != nil {
		return Profile{}, err
	}
	return r.storeParsed(parsed)
}

// ImportNamed imports a validated profile with a safe display name selected
// by the desktop. Protocol settings and secrets always come from Parse.
func (r *Repo) ImportNamed(content, sourceName, name string) (Profile, error) {
	parsed, err := Parse(content, sourceName)
	if err != nil {
		return Profile{}, err
	}
	if err = ValidateName(name); err != nil {
		return Profile{}, err
	}
	parsed.Name = name
	return r.storeParsed(parsed)
}

func (r *Repo) storeParsed(parsed Parsed) (Profile, error) {
	settings, err := json.Marshal(parsed.Settings)
	if err != nil {
		return Profile{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	ps, err := r.load()
	if err != nil {
		return Profile{}, err
	}
	now := r.now()
	p := Profile{ // no policy: everything through the VPN (004 FR-004)
		ID: store.NewID(), Name: uniqueName(ps, parsed.Name), Protocol: parsed.Protocol,
		Settings: settings, KillSwitch: true, CreatedAt: now, UpdatedAt: now,
	}
	if len(parsed.Secrets) > 0 {
		if p.SecretRef, err = r.Secrets.Put(parsed.Secrets); err != nil {
			return Profile{}, err
		}
	}
	if err := r.Store.Save(profilesDoc, profilesVersion, append(ps, p)); err != nil {
		if p.SecretRef != "" {
			_ = r.Secrets.Delete(p.SecretRef)
		}
		return Profile{}, err
	}
	return p, nil
}

// uniqueName appends " (2)", " (3)", ... until the name is unique (case-insensitive).
func uniqueName(ps []Profile, base string) string {
	taken := func(n string) bool {
		for _, p := range ps {
			if strings.EqualFold(p.Name, n) {
				return true
			}
		}
		return false
	}
	n := base
	for i := 2; taken(n); i++ {
		suffix := fmt.Sprintf(" (%d)", i)
		r := []rune(base)
		if len(r)+len(suffix) > 64 {
			r = r[:64-len(suffix)]
		}
		n = string(r) + suffix
	}
	return n
}

// Update holds the editable fields of profile.update; nil means unchanged.
type Update struct {
	Name       *string
	PolicyID   *string
	KillSwitch *bool
	// FailoverProfileID names the backup profile; "" clears it. It must be another existing profile.
	FailoverProfileID *string
}

// Update edits a profile.
func (r *Repo) Update(id string, u Update) (Profile, error) {
	if u.PolicyID != nil && *u.PolicyID != "" && r.PolicyExists != nil && !r.PolicyExists(*u.PolicyID) {
		return Profile{}, invalid("policy %s does not exist", *u.PolicyID)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	ps, err := r.load()
	if err != nil {
		return Profile{}, err
	}
	i := indexOf(ps, id)
	if i < 0 {
		return Profile{}, ErrNotFound
	}
	p := ps[i]
	if u.Name != nil {
		name := strings.TrimSpace(*u.Name)
		if err := ValidateName(name); err != nil {
			return Profile{}, err
		}
		for _, o := range ps {
			if o.ID != id && strings.EqualFold(o.Name, name) {
				return Profile{}, ErrDuplicateName
			}
		}
		p.Name = name
	}
	if u.PolicyID != nil { // "" clears it: everything through the VPN (004 FR-003)
		p.PolicyID = *u.PolicyID
	}
	if u.KillSwitch != nil {
		p.KillSwitch = *u.KillSwitch
	}
	if u.FailoverProfileID != nil {
		to := *u.FailoverProfileID
		if to == id {
			return Profile{}, invalid("a profile cannot be its own backup")
		}
		if to != "" && indexOf(ps, to) < 0 {
			return Profile{}, invalid("backup profile %s does not exist", to)
		}
		p.FailoverProfileID = to
	}
	p.UpdatedAt = r.now()
	ps[i] = p
	return p, r.Store.Save(profilesDoc, profilesVersion, ps)
}

// ClearUnknownPolicies empties the policy of profiles whose policy does not exist (004 plan D6,
// after the version-1 conversion dropped mode-off policies). It saves only when it changed
// something and returns how many profiles it changed.
func (r *Repo) ClearUnknownPolicies(exists func(string) bool) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ps, err := r.load()
	if err != nil {
		return 0, err
	}
	n := 0
	for i := range ps {
		if ps[i].PolicyID != "" && !exists(ps[i].PolicyID) {
			ps[i].PolicyID = ""
			n++
		}
	}
	if n == 0 {
		return 0, nil
	}
	return n, r.Store.Save(profilesDoc, profilesVersion, ps)
}

// Delete removes a profile and its secret blob, never its policy.
func (r *Repo) Delete(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	ps, err := r.load()
	if err != nil {
		return err
	}
	i := indexOf(ps, id)
	if i < 0 {
		return ErrNotFound
	}
	ref := ps[i].SecretRef
	ps = append(ps[:i:i], ps[i+1:]...)
	for j := range ps { // a deleted backup is no backup (spec edge case)
		if ps[j].FailoverProfileID == id {
			ps[j].FailoverProfileID = ""
		}
	}
	if err := r.Store.Save(profilesDoc, profilesVersion, ps); err != nil {
		return err
	}
	if ref != "" {
		return r.Secrets.Delete(ref)
	}
	return nil
}

func indexOf(ps []Profile, id string) int {
	for i, p := range ps {
		if p.ID == id {
			return i
		}
	}
	return -1
}
