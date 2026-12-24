//go:build (linux && !android) || darwin

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path/filepath"
	"splitway/internal/backup"
	"splitway/internal/ipc"
	"splitway/internal/policy"
	"splitway/internal/rules"
	"strings"
	"unicode/utf8"
)

type desktopIO struct {
	install        func(context.Context, io.Reader) error
	open           func(string, string) (string, error)
	save           func(string, string) (string, error)
	readClipboard  func() string
	writeClipboard func(string) bool
	showQR         func([]byte, string, string) error
	openURL        func(string) error
	activate       func() error
	notify         func(string, string) error
	releaseNotice  func(string, func()) error
	active         func() bool
}

func readSelection(path string, limit int64) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0) // #nosec G304 -- desktop file selection, no elevated privileges. Require a regular file below.
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("BAD_REQUEST: Expected a regular file")
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, errors.New("BAD_REQUEST: The file exceeds the size limit")
	}
	return b, err
}

// Always replace via a private sibling. Writing an existing public file
// in place would leave a backup with its previous access permissions.
func savePrivate(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".splitway-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
func (v *VPN) writeSelection(name, pattern string, b []byte) (bool, error) {
	path, err := v.desktop.save(filepath.Base(name), pattern)
	if err != nil || path == "" {
		return false, err
	}
	err = savePrivate(path, b)
	return err == nil, err
}

func (v *VPN) OpenTextFile() (string, error) {
	path, err := v.desktop.open("Rules", "*.txt")
	if err != nil || path == "" {
		return "", err
	}
	data, err := readSelection(path, 4<<20)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", errors.New("RULE_INVALID: Expected UTF-8 text")
	}
	return string(data), nil
}

func (v *VPN) SaveTextFile(content, filename string) (bool, error) {
	if !strings.HasSuffix(filename, ".txt") {
		filename = "splitway.txt"
	}
	return v.writeSelection(filename, "*.txt", []byte(content))
}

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

func (v *VPN) ImportPolicyFile() (*policy.Policy, error) {
	path, err := v.desktop.open("SplitWay", "*.splitway-policy")
	if err != nil || path == "" {
		return nil, err
	}
	b, err := readSelection(path, policy.MaxShareBytes)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(b) || !json.Valid(b) {
		return nil, errors.New("RULE_INVALID: Invalid policy file")
	}
	var p policy.Policy
	if err = v.call("policy.import", ipc.PolicyImportParams{Document: b}, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

func (v *VPN) SavePolicyFile(name, content string) (bool, error) {
	if len(content) > policy.MaxShareBytes || !json.Valid([]byte(content)) {
		return false, errors.New("RULE_INVALID: Invalid policy")
	}
	return v.writeSelection(policyFilename(name), "*.splitway-policy", []byte(content))
}

func (l *library) backups() backup.Repos {
	return backup.Repos{Profiles: l.profiles, Policies: l.policies, Secrets: l.secrets, Settings: l.settings}
}

func (v *VPN) ExportBackup(password string) (bool, error) {
	params := ipc.BackupExportParams{Password: password}
	if err := params.Validate(); err != nil {
		return false, err
	}
	payload, err := func() (backup.Payload, error) {
		v.dataMu.Lock()
		defer v.dataMu.Unlock()
		if err := v.lib.open(); err != nil {
			return backup.Payload{}, err
		}
		return v.lib.backups().Collect(v.AppVersion())
	}()
	if err != nil {
		return false, libraryError(err)
	}
	plain, err := json.Marshal(payload)
	if err != nil {
		return false, err
	}
	sealed, err := backup.SealContext(v.context(), plain, password)
	clear(plain)
	if err != nil {
		return false, err
	}
	if len(sealed) > ipc.MaxBackupSize {
		return false, errors.New("BACKUP_TOO_LARGE: Backup exceeds 6 MiB")
	}
	return v.writeSelection("backup.splitway-backup", "*.splitway-backup", sealed)
}
func (v *VPN) PickBackup() (string, error) {
	path, err := v.desktop.open("SplitWay", "*.splitway-backup;*.cvpnbackup")
	v.mu.Lock()
	v.backupPath = path
	v.mu.Unlock()
	if path == "" || err != nil {
		return "", err
	}
	return filepath.Base(path), nil
}
func (v *VPN) ImportBackup(password, mode string) (backup.Counts, error) {
	v.mu.Lock()
	path := v.backupPath
	v.mu.Unlock()
	var counts backup.Counts
	if path == "" || (mode != "merge" && mode != "replace") {
		return counts, errors.New("BAD_REQUEST: Choose a valid backup and restore mode")
	}
	b, err := readSelection(path, ipc.MaxBackupSize)
	if err != nil {
		return counts, err
	}
	plain, err := backup.OpenContext(v.context(), b, password)
	switch {
	case errors.Is(err, backup.ErrPassword):
		return counts, fmt.Errorf("BACKUP_PASSWORD: %w", err)
	case errors.Is(err, backup.ErrNewer):
		return counts, fmt.Errorf("BACKUP_NEWER: %w", err)
	case err != nil:
		return counts, errors.New("BACKUP_DAMAGED: Invalid backup")
	}
	var payload backup.Payload
	err = json.Unmarshal(plain, &payload)
	clear(plain)
	if err != nil {
		return counts, errors.New("BACKUP_DAMAGED: Invalid contents")
	}
	if mode == "replace" {
		if err := v.disconnectAndWait(); err != nil {
			return counts, err
		}
	}
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	if err = v.lib.open(); err != nil {
		return counts, err
	}
	if mode == "replace" && v.editingBlocked() {
		return counts, errBusy
	}
	// Foreign application paths remain visible for repair. Never broaden
	// routing by silently deleting rules for unavailable applications.
	for _, list := range payload.Lists {
		if len(list.Rules) > rules.MaxListRules {
			return counts, errors.New("RULE_INVALID: List is too large")
		}
	}
	counts, err = v.lib.backups().Restore(payload, backup.Mode(mode))
	if err == nil {
		v.notify("profile.changed", struct{}{})
		v.notify("subscription.updated", struct{}{})
	}
	return counts, libraryError(err)
}
