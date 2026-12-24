//go:build (linux && !android) || darwin

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"splitway/internal/ipc"
	"splitway/internal/platform/linux"
	"splitway/internal/profile"
	"splitway/internal/rules"
	"splitway/internal/store"
)

const testUUID = "12345678-1234-4123-a123-123456789abc"
const testVLESS = "vless://" + testUUID + "@vpn.example:443?security=tls&type=ws&path=%2Fprivate-path#Lab"

type refuseOneRead struct {
	*memoryVault
	reads int
}

func (v *refuseOneRead) get(id string) (string, error) {
	v.reads++
	if v.reads == 1 {
		return "", os.ErrPermission
	}
	return v.memoryVault.get(id)
}

type memoryVault struct {
	locked bool
	items  map[string]string
}

func (v *memoryVault) put(id, raw string) error {
	if v.locked {
		return os.ErrPermission
	}
	v.items[id] = raw
	return nil
}

func (v *memoryVault) get(id string) (string, error) {
	if v.locked || v.items[id] == "" {
		return "", os.ErrPermission
	}
	return v.items[id], nil
}

func (v *memoryVault) remove(id string) error {
	if v.locked {
		return os.ErrPermission
	}
	delete(v.items, id)
	return nil
}

func testLibrary(t *testing.T) (*library, *memoryVault) {
	t.Helper()
	v := &memoryVault{items: map[string]string{}}
	l := newLibrary(filepath.Join(t.TempDir(), "splitway"))
	l.vault = v
	return l, v
}

func TestKeyringLookupAfterPause(t *testing.T) {
	for _, tc := range []struct {
		name, op    string
		delay       time.Duration
		deny, twice bool
		wantCalls   int
		wantValue   string
	}{
		{"normal", "lookup", 0, false, false, 1, "fixture"},
		{"resume", "lookup", 55 * time.Second, false, false, 2, "fixture"},
		{"bounded", "lookup", 402 * time.Second, false, true, 2, ""},
		{"timeout", "lookup", 30 * time.Second, false, false, 1, ""},
		{"denied", "lookup", 55 * time.Second, true, false, 1, ""},
		{"store", "store", 55 * time.Second, false, false, 1, ""},
		{"clear", "clear", 55 * time.Second, false, false, 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				s := secretService{run: func(ctx context.Context, input string, args ...string) ([]byte, error) {
					calls++
					if args[0] != tc.op || args[len(args)-1] != testUUID || (input != "") != (tc.op == "store") {
						t.Fatal("keyring request changed")
					}
					if calls == 1 || tc.twice {
						time.Sleep(tc.delay)
						if tc.deny {
							return nil, os.ErrPermission
						}
						if tc.delay > 0 {
							<-ctx.Done()
							return []byte("partial"), ctx.Err()
						}
					}
					return []byte("fixture\n"), nil
				}}
				var value string
				var err error
				switch tc.op {
				case "lookup":
					value, err = s.get(testUUID)
				case "store":
					err = s.put(testUUID, "fixture")
				case "clear":
					err = s.remove(testUUID)
				}
				var wantErr error
				if tc.wantValue == "" {
					wantErr = errSecret
				}
				if calls != tc.wantCalls || value != tc.wantValue || err != wantErr {
					t.Fatalf("unexpected keyring outcome after %d calls", calls)
				}
			})
		})
	}
}

func TestImportRefusesInvalidLinkAndDeniedVault(t *testing.T) {
	l, v := testLibrary(t)
	for _, raw := range []string{"", "vless://not-a-uuid@vpn.example:443", "trojan://@vpn.example:443", testVLESS + "\n" + testVLESS} {
		if _, err := l.ImportProfile(raw, ""); err == nil || strings.Contains(err.Error(), testUUID) {
			t.Fatal("invalid import accepted or echoed")
		}
	}
	v.locked = true
	if _, err := l.ImportProfile(testVLESS, ""); err == nil || !strings.HasPrefix(err.Error(), "LINUX_SECRET: ") {
		t.Fatal("keyring permission failure hidden")
	}
	if ps, err := l.ListProfiles(); err != nil || len(ps) != 0 || len(v.items) != 0 {
		t.Fatal("failed import persisted")
	}
}

func TestProfileSecretBoundary(t *testing.T) {
	t.Run("refused", func(t *testing.T) {
		l, vault := testLibrary(t)
		p, err := l.ImportProfile(testVLESS, "")
		if err != nil {
			t.Fatal(err)
		}
		// The older copy has protection turned off.
		for _, on := range []bool{false, true} {
			if _, err = l.UpdateProfile(p.ID, "Lab", on); err != nil {
				t.Fatal(err)
			}
		}
		d := &refuseOneRead{memoryVault: vault}
		l.vault = d
		req, err := l.connectRequest(p.ID)
		if !errors.Is(err, errSecret) || d.reads != 1 || req.Link != "" {
			t.Fatal("keyring refusal allowed a second read or a stale connection")
		}
		req, err = l.connectRequest(p.ID)
		if err != nil || !req.KillSwitch || !restoresProfile(req.Link) {
			t.Fatal("new request did not load the current protected profile")
		}
	})
	t.Run("corrupt", func(t *testing.T) {
		l, _ := testLibrary(t)
		p, err := l.ImportProfile(testVLESS, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = l.UpdateProfile(p.ID, "New", true); err != nil {
			t.Fatal(err)
		}
		broken := []byte(`{"schemaVersion":1,"data":"AQID"}`)
		if err := os.WriteFile(filepath.Join(l.data.Dir, "profiles.json"), broken, 0o600); err != nil {
			t.Fatal(err)
		}
		ps, err := l.ListProfiles()
		if err != nil || len(ps) != 1 || ps[0].Name != "Lab" || !ps[0].KillSwitch {
			t.Fatal("corrupt profile document did not recover from a valid backup")
		}
	})
	l, v := testLibrary(t)
	p, err := l.ImportProfile(testVLESS, "")
	if err != nil {
		t.Fatal(err)
	}
	if p.ID == "" || p.Name != "Lab" || p.Server != "vpn.example:443" || p.Protocol != profile.VLESS || !p.KillSwitch {
		t.Fatal("wrong public metadata")
	}
	if saved, err := l.UpdateProfile(p.ID, "Lab", true); err != nil || !saved.KillSwitch {
		t.Fatal("kill switch could not be saved")
	}
	if _, err := l.UpdateProfile(p.ID, "Home", false); err != nil {
		t.Fatal(err)
	}
	ps, err := l.ListProfiles()
	if err != nil || len(ps) != 1 || ps[0].Name != "Home" || ps[0].KillSwitch {
		t.Fatal("rename lost")
	}
	view, err := json.Marshal(ps)
	if err != nil {
		t.Fatal(err)
	}
	if err := filepath.WalkDir(l.data.Dir, func(path string, d os.DirEntry, e error) error {
		if e != nil || d.IsDir() {
			return e
		}
		b, e := os.ReadFile(path)
		view = append(view, b...)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{testUUID, "private-path", "vless://"} {
		if strings.Contains(string(view), s) {
			t.Fatal("private link details in metadata or WebView")
		}
	}
	raw, mode, rs, err := l.connection(p.ID)
	if err != nil || !restoresProfile(raw) || mode != rules.Off || len(rs) != 0 {
		t.Fatal("could not restore profile without a policy")
	}
	v.locked = true
	if raw, _, _, err := l.connection(p.ID); err == nil || raw != "" {
		t.Fatal("connected while keyring locked")
	}
	if err := l.DeleteProfile(p.ID); err == nil {
		t.Fatal("ignored keyring failure")
	}
	v.locked = false
	if err := l.DeleteProfile(p.ID); err != nil || len(v.items) != 1 {
		t.Fatal("failed to remove profile or lost application key")
	}
	if _, _, _, err := l.connection(p.ID); !errors.Is(err, profile.ErrNotFound) {
		t.Fatal("could still connect deleted profile")
	}
}

func restoresProfile(raw string) bool {
	p, values, e := linux.ParseProfile(raw, "")
	return e == nil && p.Server() == "vpn.example:443" && values[profile.SecretUUID] == testUUID && strings.Contains(string(p.Settings), "private-path") && !strings.Contains(raw, "#Lab")
}

func TestSettingsAndAutostart(t *testing.T) {
	l, _ := testLibrary(t)
	yes, no := true, false
	ru, bad := "ru", "unknown"
	if _, err := l.SetSettings(ipc.SettingsParams{Language: &bad}); err == nil {
		t.Fatal("invalid language")
	}
	if _, err := l.SetSettings(ipc.SettingsParams{Language: &ru, StartWithWindows: &yes, KeepRunning: &yes}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(l.data.Dir), "autostart", "splitway.desktop")
	if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), "Exec=/usr/bin/splitway --autostart") {
		t.Fatal("missing startup entry")
	}
	if _, err := l.SetSettings(ipc.SettingsParams{ConnectOnStart: &yes, StartWithWindows: &no}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("left startup entry")
	}
	if s, err := l.GetSettings(); err != nil || s.Language != "ru" || !s.KeepRunning || !s.ConnectOnStart || s.StartWithWindows {
		t.Fatal("lost partial update")
	}
}

func TestPreviewMigrationAndLockedRecovery(t *testing.T) {
	l, v := testLibrary(t)
	id := store.NewID()
	old := Profile{ID: id, Name: "Prior", Server: "vpn.example:443", Protocol: profile.VLESS, KillSwitch: true}
	meta := store.New(l.data.Dir)
	if err := meta.Save("profiles", 1, []Profile{old}); err != nil {
		t.Fatal(err)
	}
	v.items[id] = testVLESS
	v.locked = true
	if _, e := l.ListProfiles(); !errors.Is(e, errSecret) {
		t.Fatal("locked migration didn't fail")
	}
	v.locked = false
	ps, e := l.ListProfiles()
	if e != nil || len(ps) != 1 || ps[0].Name != old.Name || ps[0].ID != id || !ps[0].KillSwitch || v.items[id] != "" {
		t.Fatal("migration lost metadata or old secret not retired")
	}
	other := newLibrary(l.data.Dir)
	other.vault = v
	if raw, _, _, e := other.connection(id); e != nil || !restoresProfile(raw) {
		t.Fatal("could not reopen migrated profile")
	}
	v.locked = true
	if _, e := other.ListProfiles(); !errors.Is(e, errSecret) {
		t.Fatal("locked library exposed private settings")
	}
}

func TestLinkMetadataCannotEchoUUID(t *testing.T) {
	l, _ := testLibrary(t)
	raw := strings.TrimSuffix(testVLESS, "Lab") + testUUID
	p, err := l.ImportProfile(raw, "")
	if err != nil || p.Name != "VLESS" {
		t.Fatal("the credential was used as the display name")
	}
	copy, err := l.ImportProfile(raw, "")
	if err != nil || copy.Name != "VLESS (2)" || copy.ID == p.ID {
		t.Fatal("duplicate profile lost its independent identity")
	}
	if _, err := l.UpdateProfile(copy.ID, "vless", false); err == nil {
		t.Fatal("duplicate name allowed")
	}
	if _, err := l.UpdateProfile(copy.ID, raw, false); err == nil {
		t.Fatal("URL accepted as a public display name")
	}
}

type blockMetadataWrite struct {
	*memoryVault
	dir string
}

func (v blockMetadataWrite) put(id, raw string) error {
	if err := os.Mkdir(filepath.Join(v.dir, "keyref.json"), 0o700); err != nil {
		return err
	}
	return v.memoryVault.put(id, raw)
}

func TestImportRollsBackOnMetadataFailure(t *testing.T) {
	l, v := testLibrary(t)
	l.vault = blockMetadataWrite{v, l.data.Dir}
	if _, err := l.ImportProfile(testVLESS, ""); err == nil || len(v.items) != 0 {
		t.Fatal("metadata failed but left an orphan credential")
	}
}
