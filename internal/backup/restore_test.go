package backup

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"splitway/internal/policy"
	"splitway/internal/profile"
	"splitway/internal/rules"
	"splitway/internal/store"
)

type xorProtector struct{}

func (xorProtector) Protect(b []byte) ([]byte, error)   { return xor(b), nil }
func (xorProtector) Unprotect(b []byte) ([]byte, error) { return xor(b), nil }
func xor(b []byte) []byte {
	o := make([]byte, len(b))
	for i := range b {
		o[i] = b[i] ^ 0x5a
	}
	return o
}

func newRepos(t *testing.T) Repos {
	t.Helper()
	dir := t.TempDir()
	st := store.New(dir)
	pol := &policy.Repo{Store: st}
	sec := &store.Secrets{Dir: filepath.Join(dir, "secrets"), P: xorProtector{}}
	return Repos{
		Profiles: &profile.Repo{Store: st, Secrets: sec},
		Policies: pol,
		Secrets:  sec,
		Settings: &store.SettingsRepo{Store: st},
	}
}

func sampleProfile(t *testing.T, r Repos, file, name string) profile.Profile {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "tests", "testdata", "profiles", "valid", file))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if rest, ok := strings.CutPrefix(s, "# expect: "); ok {
		_, s, _ = strings.Cut(rest, "\n")
	}
	p, err := r.Profiles.Import(s, name)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// source builds the state that gets backed up: Home (AmneziaWG, policy Office with one
// blacklist rule) and Work (OpenVPN, no policy, Home as its backup).
func source(t *testing.T) (Repos, Payload) {
	t.Helper()
	r := newRepos(t)
	home := sampleProfile(t, r, "awg31-amnezia.conf", "Home.conf")
	work := sampleProfile(t, r, "ovpn-cert.ovpn", "Work.ovpn")
	office, err := r.Policies.SavePolicy(policy.Policy{Name: "Office", Mode: rules.Blacklist})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Policies.SaveList(rules.List{ID: office.ListID, Rules: []rules.Rule{{Kind: rules.Domain, Value: "bank.example"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Profiles.Update(home.ID, profile.Update{PolicyID: &office.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Profiles.Update(work.ID, profile.Update{FailoverProfileID: &home.ID}); err != nil {
		t.Fatal(err)
	}
	_, _ = r.Settings.Update(func(s *store.Settings) error {
		s.Language, s.KeepRunning, s.LastProfileID = "ru", true, work.ID
		return nil
	})
	p, err := r.Collect("0.3.0-test")
	if err != nil {
		t.Fatal(err)
	}
	return r, p
}

func byName(t *testing.T, r Repos, name string) profile.Profile {
	t.Helper()
	ps, _ := r.Profiles.List()
	for _, p := range ps {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("no profile %q", name)
	return profile.Profile{}
}

func secretFiles(t *testing.T, r Repos) int {
	t.Helper()
	es, _ := os.ReadDir(r.Secrets.Dir)
	return len(es)
}

func TestCollect(t *testing.T) {
	src, p := source(t)
	if len(p.Profiles) != 2 || len(p.Policies) != 1 || len(p.Lists) != 1 || p.ClientVersion != "0.3.0-test" || p.CreatedAt.IsZero() {
		t.Fatalf("payload %d profiles, %d policies, %d lists, %q", len(p.Profiles), len(p.Policies), len(p.Lists), p.ClientVersion)
	}
	home := byName(t, src, "Home")
	want, _ := src.Secrets.Get(home.SecretRef)
	for _, e := range p.Profiles {
		if e.Profile.SecretRef != "" {
			t.Error("secret ref exported: it means nothing on another computer")
		}
		if e.Profile.Name == "Home" && e.Secrets[profile.SecretPrivateKey] != want[profile.SecretPrivateKey] {
			t.Error("private key not in the payload")
		}
	}
}

func TestRestoreMerge(t *testing.T) {
	src, p := source(t)
	dst := newRepos(t)
	sampleProfile(t, dst, "awg31-amnezia.conf", "Home.conf") // clashes with the backup's Home
	before, _ := dst.Settings.Get()

	got, err := dst.Restore(p, Merge)
	if err != nil {
		t.Fatal(err)
	}
	if got != (Counts{Profiles: 2, Policies: 1, Lists: 1}) {
		t.Fatalf("counts %+v", got)
	}
	ps, _ := dst.Profiles.List()
	if len(ps) != 3 {
		t.Fatalf("%d profiles, want 3", len(ps))
	}
	home2, work := byName(t, dst, "Home (из копии)"), byName(t, dst, "Work")
	srcHome := byName(t, src, "Home")
	if home2.ID == srcHome.ID {
		t.Error("merge kept the backup's ids")
	}
	if work.FailoverProfileID != home2.ID {
		t.Errorf("backup link %q, want the restored Home %q", work.FailoverProfileID, home2.ID)
	}
	if work.PolicyID != "" {
		t.Errorf("Work got policy %q, want none", work.PolicyID)
	}
	office, err := dst.Policies.Get(home2.PolicyID)
	if err != nil || office.Name != "Office" || office.Mode != rules.Blacklist {
		t.Fatalf("Home's policy %+v %v", office, err)
	}
	bl, err := dst.Policies.GetList(office.ListID)
	if err != nil || len(bl.Rules) != 1 || bl.Rules[0].Value != "bank.example" {
		t.Fatalf("Office blacklist %+v %v", bl, err)
	}
	pols, _ := dst.Policies.ListPolicies()
	names := []string{}
	for _, x := range pols {
		names = append(names, x.Name)
	}
	slices.Sort(names)
	if strings.Join(names, ",") != "Office" {
		t.Errorf("policies %v", names)
	}
	sec, err := dst.Secrets.Get(home2.SecretRef)
	srcSec, _ := src.Secrets.Get(srcHome.SecretRef)
	if err != nil || sec[profile.SecretPrivateKey] != srcSec[profile.SecretPrivateKey] {
		t.Fatalf("secrets not restored: %v", err)
	}
	if after, _ := dst.Settings.Get(); after != before {
		t.Errorf("merge changed the settings: %+v", after)
	}
}

func TestRestoreReplace(t *testing.T) {
	src, p := source(t)
	dst := newRepos(t)
	old := sampleProfile(t, dst, "awg31-amnezia.conf", "Old.conf")

	p.Settings.UpdateCheck, p.Settings.PresetUpdates, p.Settings.AutoDownload = "on", true, true
	p.Settings.LastUpdateCheck, p.Settings.SkippedVersion = "2026-12-10T00:00:00Z", "3.0.0"
	p.Settings.LastUpdateSuccess, p.Settings.UpdateFailureCount = "2026-12-09T00:00:00Z", 1
	p.Settings.UpdateRetryAfter = "2026-12-10T01:00:00Z"
	got, err := dst.Restore(p, Replace)
	if err != nil {
		t.Fatal(err)
	}
	if got != (Counts{Profiles: 2, Policies: 1, Lists: 1}) {
		t.Fatalf("counts %+v", got)
	}
	ps, _ := dst.Profiles.List()
	srcPs, _ := src.Profiles.List()
	if len(ps) != 2 || ps[0].ID != srcPs[0].ID || ps[1].ID != srcPs[1].ID {
		t.Fatalf("profiles after replace %+v", ps)
	}
	if _, err := dst.Secrets.Get(old.SecretRef); err == nil {
		t.Error("the replaced profile's secret blob is left")
	}
	if n := secretFiles(t, dst); n != 2 {
		t.Errorf("%d secret blobs, want 2", n)
	}
	s, _ := dst.Settings.Get()
	if s.UpdateCheck != "unset" || s.AutoDownload || s.PresetUpdates || s.LastUpdateCheck != "" || s.SkippedVersion != "" ||
		s.LastUpdateSuccess != "" || s.UpdateFailureCount != 0 || s.UpdateRetryAfter != "" {
		t.Errorf("backup changed local update settings: %+v", s)
	}
	if s.Language != "ru" || s.KeepRunning || s.LastProfileID != byName(t, dst, "Work").ID {
		t.Errorf("settings %+v: language and last profile restored, keepRunning stays this computer's", s)
	}
}

func TestRestoreInvalidChangesNothing(t *testing.T) {
	_, good := source(t)
	clone := func() Payload {
		b, _ := json.Marshal(good)
		var p Payload
		_ = json.Unmarshal(b, &p)
		return p
	}
	badProfile := clone()
	badProfile.Profiles[1].Profile.Settings = json.RawMessage(`{"remotes":"not a list"}`)
	noKey := clone()
	for i := range noKey.Profiles {
		if noKey.Profiles[i].Profile.Protocol == profile.AmneziaWG {
			delete(noKey.Profiles[i].Secrets, profile.SecretPrivateKey)
		}
	}
	badList := clone()
	badList.Lists[0].Rules = append(badList.Lists[0].Rules, rules.Rule{Kind: rules.CIDR, Value: "not a cidr"})
	danglingPolicy := clone()
	danglingPolicy.Policies[0].ListID = "missing"

	for name, c := range map[string]struct {
		p    Payload
		rule bool
	}{"profile settings": {badProfile, false}, "missing key": {noKey, false}, "rule list": {badList, true}, "policy list link": {danglingPolicy, false}} {
		for _, mode := range []Mode{Merge, Replace} {
			t.Run(name+" "+string(mode), func(t *testing.T) {
				dst := newRepos(t)
				keep := sampleProfile(t, dst, "ovpn-cert.ovpn", "Keep.ovpn")
				blobs := secretFiles(t, dst)
				_, err := dst.Restore(c.p, mode)
				var pe *profile.InvalidError
				var le *policy.InvalidError
				switch {
				case err == nil:
					t.Fatal("restored an invalid backup")
				case c.rule && (!errors.As(err, &le) || !le.Rule):
					t.Fatalf("err %v, want a rule error", err)
				case !c.rule && !errors.As(err, &pe) && !errors.As(err, &le):
					t.Fatalf("err %T %v, want an invalid-item error", err, err)
				}
				ps, _ := dst.Profiles.List()
				if len(ps) != 1 || ps[0].ID != keep.ID || secretFiles(t, dst) != blobs {
					t.Fatalf("state changed: %d profiles, %d blobs", len(ps), secretFiles(t, dst))
				}
			})
		}
	}
}

func reopen(t *testing.T, prev Repos) Repos {
	t.Helper()
	st := store.New(prev.Profiles.Store.Dir)
	if err := st.RecoverRestore(prev.Secrets); err != nil {
		t.Fatal(err)
	}
	return Repos{
		Profiles: &profile.Repo{Store: st, Secrets: prev.Secrets},
		Policies: &policy.Repo{Store: st},
		Settings: &store.SettingsRepo{Store: st},
		Secrets:  prev.Secrets,
	}
}

func checkUnchanged(t *testing.T, dst Repos, before Payload) {
	t.Helper()
	got, err := reopen(t, dst).Collect(before.ClientVersion)
	if err != nil {
		t.Fatal(err)
	}
	got.CreatedAt = before.CreatedAt
	if !reflect.DeepEqual(got, before) || secretFiles(t, dst) != len(before.Profiles) {
		t.Fatal("snapshot or its keys changed after failed restore")
	}
}

func TestRestoreValidationBeforeWrites(t *testing.T) {
	for name, damage := range map[string]func(*Payload){
		"language":           func(p *Payload) { p.Settings.Language = "de" },
		"duplicate profile":  func(p *Payload) { p.Profiles = append(p.Profiles, p.Profiles[0]) },
		"duplicate list":     func(p *Payload) { p.Lists = append(p.Lists, p.Lists[0]) },
		"duplicate policy":   func(p *Payload) { p.Policies = append(p.Policies, p.Policies[0]) },
		"dangling failover":  func(p *Payload) { p.Profiles[0].Profile.FailoverProfileID = "missing" },
		"self failover":      func(p *Payload) { p.Profiles[0].Profile.FailoverProfileID = p.Profiles[0].Profile.ID },
		"missing profile ID": func(p *Payload) { p.Profiles[0].Profile.ID = "" },
		"two policies sharing a list": func(p *Payload) {
			second := p.Policies[0]
			second.ID = "other"
			p.Policies = append(p.Policies, second)
		},
	} {
		for _, mode := range []Mode{Merge, Replace} {
			if mode == Merge && name == "language" {
				continue
			} // archive settings ignored
			t.Run(name+" "+string(mode), func(t *testing.T) {
				dst, before := source(t)
				_, incoming := source(t)
				damage(&incoming)
				dst.Secrets.Secure = func(string) error {
					t.Fatal("secret write before validation")
					return nil
				}
				if _, err := dst.Restore(incoming, mode); err == nil {
					t.Fatal("bad snapshot accepted")
				}
				checkUnchanged(t, dst, before)
			})
		}
	}
}

func TestRestoreInterruptedSecretWrite(t *testing.T) {
	for _, mode := range []Mode{Merge, Replace} {
		t.Run(string(mode), func(t *testing.T) {
			dst, before := source(t)
			_, incoming := source(t)
			for i := range incoming.Profiles {
				incoming.Profiles[i].Profile.Name += " incoming"
			}
			failure := errors.New("secret store unavailable")
			count := 0
			dst.Secrets.Secure = func(string) error {
				count++
				if count == 2 {
					return failure
				}
				return nil
			}
			if _, err := dst.Restore(incoming, mode); !errors.Is(err, failure) {
				t.Fatalf("restore error %v", err)
			}
			checkUnchanged(t, dst, before)
		})
	}
}

func TestRestoreRestartPreservesLocalPreferences(t *testing.T) {
	dst, _ := source(t)
	_, incoming := source(t)
	local, err := dst.Settings.Update(func(s *store.Settings) error {
		s.SkippedVersion, s.LastUpdateCheck = "1.2.3", "2026-12-10T00:00:00Z"
		s.PresetUpdates, s.UpdateCheck, s.StartWithWindows = true, "on", true
		s.AutoDownload = true
		s.LastUpdateSuccess, s.UpdateFailureCount = "2026-12-09T00:00:00Z", 2
		s.UpdateRetryAfter = "2026-12-10T01:00:00Z"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	incoming.Settings.Language = "" // older archive without this field
	incoming.Settings.KeepRunning = false
	incoming.Settings.LastProfileID = "deleted" // an old UI hint can outlive a profile
	incoming.Settings.MuteNotifications = true
	incoming.Settings.DisabledNotifications[store.NotifyConnected] = true
	if _, err := dst.Restore(incoming, Replace); err != nil {
		t.Fatal(err)
	}
	restarted := reopen(t, dst)
	local.LastProfileID, local.MuteNotifications = "", true
	local.DisabledNotifications[store.NotifyConnected] = true
	if got, err := restarted.Settings.Get(); err != nil || got != local {
		t.Fatalf("restore changed local preferences on restart: %+v, %v", got, err)
	}
	after, err := restarted.Collect("test")
	if err != nil {
		t.Fatal(err)
	}
	// The export carries neither a local retry deadline nor consent to download.
	local.AutoDownload = false
	local.LastUpdateCheck, local.LastUpdateSuccess = "", ""
	local.UpdateFailureCount, local.UpdateRetryAfter = 0, ""
	if len(after.Lists) != 1 || after.Lists[0].Version == "" || after.Lists[0].Version == incoming.Lists[0].Version {
		t.Fatal("restored list reused a stale editor revision")
	}
	incoming.Lists[0].Version = after.Lists[0].Version
	if after.Settings != local || !reflect.DeepEqual(incoming.Profiles, after.Profiles) ||
		!reflect.DeepEqual(incoming.Policies, after.Policies) || !reflect.DeepEqual(incoming.Lists, after.Lists) {
		t.Fatal("snapshot or local settings changed on restart")
	}
}

func TestRestoreSerializesWithRepositoryEdits(t *testing.T) {
	dst, before := source(t)
	_, incoming := source(t)
	for i := range incoming.Profiles {
		incoming.Profiles[i].Profile.Name += " incoming"
	}
	// Block a normal settings read-modify-write after its read. The restore must
	// wait for the local edit, including the per-machine preference it changes.
	ready, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 2)
	go func() {
		_, err := dst.Settings.Update(func(s *store.Settings) error {
			close(ready)
			<-release
			s.UpdateCheck = "on"
			return nil
		})
		done <- err
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("edit failed %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("edit hung")
	}
	go func() {
		_, err := dst.Restore(incoming, Merge)
		done <- err
	}()
	select {
	case err := <-done:
		close(release)
		t.Fatalf("restore bypassed an in-flight edit: %v", err)
	case <-time.After(50 * time.Millisecond):
		close(release)
	}
	for range 2 {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("restore deadlocked")
		}
	}
	restored, err := reopen(t, dst).Collect("test")
	if err != nil || restored.Settings.UpdateCheck != "on" || len(restored.Profiles) != len(incoming.Profiles)+len(before.Profiles) {
		t.Fatalf("merge lost edits or keys %v", err)
	}
	// A second generation can replace the first without leaving its blobs.
	if _, err := dst.Restore(incoming, Replace); err != nil {
		t.Fatal(err)
	}
	if n := secretFiles(t, dst); n != len(incoming.Profiles) {
		t.Fatalf("after second switch: %d secrets", n)
	}
	if _, err := reopen(t, dst).Collect("test"); err != nil {
		t.Fatal(err)
	}
}

func TestMergeSameBackupTwice(t *testing.T) {
	_, p := source(t)
	dst := newRepos(t)
	for i := 0; i < 2; i++ {
		n, err := dst.Restore(p, Merge)
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 && n != (Counts{}) {
			t.Fatalf("duplicate data: %+v", n)
		}
	}
}
