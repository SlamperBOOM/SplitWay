package subscription

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"customvpnclient/internal/policy"
	"customvpnclient/internal/profile"
	"customvpnclient/internal/rules"
	"customvpnclient/internal/store"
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

// env is a service over a temp store whose fetch serves body and headers.
type env struct {
	svc       *Service
	profiles  *profile.Repo
	policies  *policy.Repo
	secrets   *store.Secrets
	body      string
	header    http.Header
	fetchErr  error
	fetches   int
	connected string
	now       time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	st := store.New(dir)
	e := &env{body: plain, header: http.Header{"Profile-Title": {"Lab"}}, now: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)}
	e.policies = &policy.Repo{Store: st}
	e.secrets = &store.Secrets{Dir: filepath.Join(dir, "secrets"), P: xorProtector{}}
	e.profiles = &profile.Repo{Store: st, Secrets: e.secrets, DefaultPolicy: e.policies.EnsureDefault}
	e.svc = &Service{Store: st, Secrets: e.secrets, Profiles: e.profiles,
		Fetch: func(_ context.Context, url string) ([]byte, http.Header, error) {
			e.fetches++
			if url != "https://sub.example.com/api/sub/token" {
				return nil, nil, errors.New("wrong URL " + url)
			}
			return []byte(e.body), e.header, e.fetchErr
		},
		Connected: func() string { return e.connected },
		Now:       func() time.Time { return e.now },
	}
	return e
}

func (e *env) subProfiles(t *testing.T, id string) map[string]profile.Profile {
	t.Helper()
	ps, err := e.profiles.List()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]profile.Profile{}
	for _, p := range ps {
		if p.SubscriptionID == id {
			out[p.Name] = p
		}
	}
	return out
}

func TestAddCreatesProfiles(t *testing.T) {
	e := newEnv(t)
	s, err := e.svc.Add(context.Background(), "https://sub.example.com/api/sub/token")
	if err != nil {
		t.Fatal(err)
	}
	if s.Title != "Lab" || s.IntervalHours != 24 || len(s.Rejected) != 1 || len(s.ProfileIDs) != 3 || !s.LastFetch.Equal(e.now) {
		t.Fatalf("subscription %+v", s)
	}
	if s.URLRef != "" {
		t.Error("the URL's secret ref is returned to callers")
	}
	ps := e.subProfiles(t, s.ID)
	if len(ps) != 3 || ps["Amsterdam"].Protocol != profile.VLESS || !ps["Berlin"].KillSwitch {
		t.Fatalf("profiles %+v", ps)
	}
	list, _ := e.svc.List()
	if len(list) != 1 || list[0].ID != s.ID || list[0].URLRef != "" {
		t.Fatalf("list %+v", list)
	}
}

func TestAddFailureStoresNothing(t *testing.T) {
	e := newEnv(t)
	e.fetchErr = &FetchError{Msg: "the server answered HTTP 403"}
	if _, err := e.svc.Add(context.Background(), "https://sub.example.com/api/sub/token"); err == nil {
		t.Fatal("added a subscription whose fetch failed")
	}
	if list, _ := e.svc.List(); len(list) != 0 {
		t.Fatalf("list %+v", list)
	}
	if blobs, _ := filepath.Glob(filepath.Join(e.secrets.Dir, "*")); len(blobs) != 0 {
		t.Errorf("secret blobs left: %v", blobs)
	}
}

func TestRefreshMatchesProfiles(t *testing.T) {
	e := newEnv(t)
	s, err := e.svc.Add(context.Background(), "https://sub.example.com/api/sub/token")
	if err != nil {
		t.Fatal(err)
	}
	before := e.subProfiles(t, s.ID)
	// The user renames Amsterdam, gives Berlin its own policy and switches its kill switch off.
	bl, _ := e.policies.SaveList(rules.List{Name: "b", Rules: []rules.Rule{}})
	wl, _ := e.policies.SaveList(rules.List{Name: "w", Rules: []rules.Rule{}})
	office, _ := e.policies.SavePolicy(policy.Policy{Name: "Office", Mode: rules.Blacklist, BlacklistListID: bl.ID, WhitelistListID: wl.ID})
	name, off := "Home NL", false
	if _, err := e.profiles.Update(before["Amsterdam"].ID, profile.Update{Name: &name}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.profiles.Update(before["Berlin"].ID, profile.Update{PolicyID: &office.ID, KillSwitch: &off}); err != nil {
		t.Fatal(err)
	}

	// New content: Amsterdam moves to another path (same server and id), Berlin stays, Paris is
	// gone, Rome is new.
	e.body = strings.Join([]string{
		strings.Replace(linkVLESS, "%2Fws", "%2Fws2", 1),
		linkTrojan,
		"trojan://other-fake-password@203.0.113.31:443?security=tls#Rome",
	}, "\n")
	e.header = http.Header{"Profile-Title": {"Lab 2"}, "Profile-Update-Interval": {"6"}}
	e.now = e.now.Add(time.Hour)
	s, err = e.svc.Refresh(context.Background(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	after := e.subProfiles(t, s.ID)
	if len(after) != 3 || s.Title != "Lab 2" || s.IntervalHours != 6 || len(s.Rejected) != 0 {
		t.Fatalf("after refresh %d profiles, %+v", len(after), s)
	}
	ams := after["Home NL"]
	if ams.ID != before["Amsterdam"].ID || !strings.Contains(string(ams.Settings), `"/ws2"`) {
		t.Errorf("Amsterdam not updated in place: %+v", ams)
	}
	if b := after["Berlin"]; b.ID != before["Berlin"].ID || b.PolicyID != office.ID || b.KillSwitch {
		t.Errorf("Berlin lost its local settings: %+v", b)
	}
	if _, ok := after["Paris"]; ok {
		t.Error("Paris was removed from the subscription but kept")
	}
	if _, err := e.secrets.Get(before["Paris"].SecretRef); err == nil {
		t.Error("the removed profile's secrets are left")
	}
	if _, ok := after["Rome"]; !ok {
		t.Error("Rome not added")
	}
	// A changed password is a different profile (FR-024).
	e.body = strings.Replace(linkTrojan, "fake-trojan-password", "new-fake-password", 1)
	s, _ = e.svc.Refresh(context.Background(), s.ID)
	if b := e.subProfiles(t, s.ID)["Berlin"]; b.ID == before["Berlin"].ID {
		t.Error("a profile with another password matched the old one")
	}
}

func TestRefreshKeepsConnectedProfile(t *testing.T) {
	e := newEnv(t)
	s, _ := e.svc.Add(context.Background(), "https://sub.example.com/api/sub/token")
	paris := e.subProfiles(t, s.ID)["Paris"]
	e.connected = paris.ID
	e.body = strings.Join([]string{linkVLESS, linkTrojan}, "\n")
	s, err := e.svc.Refresh(context.Background(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := e.subProfiles(t, s.ID)["Paris"]; !ok || !slices.Contains(s.PendingRemoval, paris.ID) {
		t.Fatalf("the connected profile was removed or not marked: %+v", s)
	}
	if err := e.svc.Reap(); err != nil { // still connected
		t.Fatal(err)
	}
	if _, ok := e.subProfiles(t, s.ID)["Paris"]; !ok {
		t.Fatal("removed while connected")
	}
	e.connected = ""
	if err := e.svc.Reap(); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.subProfiles(t, s.ID)["Paris"]; ok {
		t.Fatal("not removed after disconnect")
	}
	list, _ := e.svc.List()
	if len(list[0].PendingRemoval) != 0 {
		t.Errorf("pending %v", list[0].PendingRemoval)
	}
}

func TestRefreshFailureKeepsProfiles(t *testing.T) {
	e := newEnv(t)
	s, _ := e.svc.Add(context.Background(), "https://sub.example.com/api/sub/token")
	e.fetchErr = &FetchError{Msg: "the server answered HTTP 502"}
	e.now = e.now.Add(25 * time.Hour)
	if _, err := e.svc.Refresh(context.Background(), s.ID); err == nil {
		t.Fatal("refresh succeeded")
	}
	list, _ := e.svc.List()
	if list[0].LastError != "the server answered HTTP 502" || len(e.subProfiles(t, s.ID)) != 3 {
		t.Fatalf("after a failed refresh %+v", list[0])
	}
}

func TestDue(t *testing.T) {
	e := newEnv(t)
	if ids := e.svc.Due(e.now); len(ids) != 0 {
		t.Fatalf("due without subscriptions: %v", ids)
	}
	s, _ := e.svc.Add(context.Background(), "https://sub.example.com/api/sub/token")
	if ids := e.svc.Due(e.now.Add(23 * time.Hour)); len(ids) != 0 {
		t.Errorf("due before its interval: %v", ids)
	}
	if ids := e.svc.Due(e.now.Add(24 * time.Hour)); len(ids) != 1 || ids[0] != s.ID {
		t.Errorf("not due after its interval: %v", ids)
	}
	e.fetchErr = &FetchError{Msg: "down"}
	e.now = e.now.Add(24 * time.Hour)
	_, _ = e.svc.Refresh(context.Background(), s.ID)
	if ids := e.svc.Due(e.now.Add(59 * time.Minute)); len(ids) != 0 {
		t.Errorf("retried within the hour after a failure: %v", ids)
	}
	if ids := e.svc.Due(e.now.Add(time.Hour)); len(ids) != 1 {
		t.Errorf("no retry an hour after a failure: %v", ids)
	}
}

func TestDelete(t *testing.T) {
	for _, withProfiles := range []bool{false, true} {
		e := newEnv(t)
		s, _ := e.svc.Add(context.Background(), "https://sub.example.com/api/sub/token")
		if err := e.svc.Delete(s.ID, withProfiles); err != nil {
			t.Fatal(err)
		}
		ps, _ := e.profiles.List()
		if withProfiles && len(ps) != 0 || !withProfiles && (len(ps) != 3 || ps[0].SubscriptionID != "") {
			t.Errorf("deleteProfiles=%v: %d profiles left, %+v", withProfiles, len(ps), ps)
		}
		if list, _ := e.svc.List(); len(list) != 0 {
			t.Errorf("subscription left: %+v", list)
		}
		blobs, _ := filepath.Glob(filepath.Join(e.secrets.Dir, "*"))
		if want := map[bool]int{false: 3, true: 0}[withProfiles]; len(blobs) != want {
			t.Errorf("deleteProfiles=%v: %d secret blobs, want %d (the URL's is gone)", withProfiles, len(blobs), want)
		}
	}
	if err := newEnv(t).svc.Delete("missing", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting a missing subscription: %v", err)
	}
}
