package policy

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"splitway/internal/rules"
	"splitway/internal/store"
)

func TestImportShareRollsBackListOnPublishFailure(t *testing.T) {
	r := newRepo(t, nil)
	if _, err := r.SavePolicy(Policy{Name: "Existing", Mode: rules.Blacklist}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(r.Store.Dir, "policies.json")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".bak", original, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	// The store reads the backup but cannot replace the directory when publishing.
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	const input = `{"format":"splitway-policy","version":1,"name":"Copy","mode":"whitelist","rules":[{"kind":"domain","value":"example.org"}]}`
	if _, err := r.ImportShare([]byte(input)); err == nil {
		t.Fatal("publication unexpectedly succeeded")
	}
	lists, err := r.Lists()
	if err != nil || len(lists) != 1 || lists[0].Name != "Existing" {
		t.Fatalf("lists after failure %+v, %v", lists, err)
	}
}

func newRepo(t *testing.T, inUse map[string][]string) *Repo {
	t.Helper()
	return &Repo{Store: store.New(t.TempDir()), InUse: func(id string) ([]string, error) { return inUse[id], nil }}
}

// D3: a policy owns its list; create makes it, rename renames it, delete removes it.
func TestPolicyOwnsItsList(t *testing.T) {
	r := newRepo(t, nil)
	p, err := r.SavePolicy(Policy{Name: "Banks", Mode: rules.Blacklist, ListID: "ignored"})
	if err != nil {
		t.Fatal(err)
	}
	if p.ID == "" || p.ListID == "" || p.ListID == "ignored" {
		t.Fatalf("created %+v", p)
	}
	p0List := p.ListID
	l, err := r.GetList(p.ListID)
	if err != nil || l.Name != "Banks" || len(l.Rules) != 0 {
		t.Fatalf("list %+v, %v", l, err)
	}

	other, err := r.SavePolicy(Policy{Name: "Other", Mode: rules.Whitelist})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.SaveList(rules.List{Name: "x"}); err == nil {
		t.Fatal("a list without a policy was created")
	}
	p.Name, p.Mode, p.ListID = "Banks and government", rules.Whitelist, other.ListID
	saved, err := r.SavePolicy(p)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ListID != p0List || saved.Mode != rules.Whitelist {
		t.Fatalf("update changed the list or lost the mode: %+v", saved)
	}
	if l, _ := r.GetList(saved.ListID); l.Name != "Banks and government" {
		t.Fatalf("list not renamed: %q", l.Name)
	}

	if err := r.DeletePolicy(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.GetList(saved.ListID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("list kept after delete: %v", err)
	}
	if _, err := r.Get(p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("policy kept: %v", err)
	}
}

func TestSavePolicyUnknownID(t *testing.T) {
	r := newRepo(t, nil)
	if _, err := r.SavePolicy(Policy{ID: "nope", Name: "n", Mode: rules.Blacklist}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestDeleteUsedPolicyNamesProfiles(t *testing.T) {
	r := newRepo(t, nil)
	p, err := r.SavePolicy(Policy{Name: "Banks", Mode: rules.Blacklist})
	if err != nil {
		t.Fatal(err)
	}
	r.InUse = func(id string) ([]string, error) {
		if id == p.ID {
			return []string{"Home — Amsterdam", "Provider NL — Amsterdam"}, nil
		}
		return nil, nil
	}
	err = r.DeletePolicy(p.ID)
	var inv *InvalidError
	if !errors.As(err, &inv) || inv.Msg != "the policy is used by: Home — Amsterdam, Provider NL — Amsterdam" {
		t.Fatalf("got %v", err)
	}
	if _, err := r.Get(p.ID); err != nil {
		t.Fatal("refused delete removed the policy")
	}
}

func TestForProfile(t *testing.T) {
	r := newRepo(t, nil)
	p, err := r.SavePolicy(Policy{Name: "Work", Mode: rules.Whitelist})
	if err != nil {
		t.Fatal(err)
	}
	if got, found, err := r.ForProfile(""); err != nil || !found || got != None {
		t.Fatalf("empty ID: %+v %v %v", got, found, err)
	}
	if got, found, err := r.ForProfile("missing"); err != nil || found || got != None {
		t.Fatalf("missing ID: %+v %v %v", got, found, err)
	}
	if got, found, err := r.ForProfile(p.ID); err != nil || !found || got != p {
		t.Fatalf("existing: %+v %v %v", got, found, err)
	}
	// A store that cannot be read fails the lookup; it never becomes "no policy" (fail-closed).
	if err := r.Store.Save(policiesDoc, docVersion+1, []Policy{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.ForProfile(p.ID); err == nil {
		t.Fatal("read error swallowed")
	}
}

func TestListVersionsCoverLegacyListsAndBatchChanges(t *testing.T) {
	r := newRepo(t, nil)
	pol, err := r.SavePolicy(Policy{Name: "Legacy", Mode: rules.Blacklist})
	if err != nil {
		t.Fatal(err)
	}
	// The deployed schema omitted version even for nonempty lists.
	old := rules.List{ID: pol.ListID, Name: pol.Name, Rules: []rules.Rule{{Kind: rules.Domain, Value: "example.org"}}}
	if err := r.Store.Save(rulelistsDoc, docVersion, []rules.List{old}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := r.GetList(pol.ListID)
	if err != nil || len(snapshot.Rules) != 1 || snapshot.Version != "" {
		t.Fatalf("legacy read: %v", err)
	}
	current, err := r.SaveList(snapshot)
	if err != nil || current.Version == "" {
		t.Fatalf("first version: %v", err)
	}
	if _, err := r.SaveList(old); !errors.Is(err, ErrListChanged) {
		t.Fatalf("unversioned overwrite: %v", err)
	}
	if err := r.EditLists(func(ls []rules.List) (bool, error) {
		ls[0].Rules[0].Comment = "batch change"
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SaveList(current); !errors.Is(err, ErrListChanged) {
		t.Fatalf("batch edit not protected: %v", err)
	}
	got, err := r.GetList(pol.ListID)
	if err != nil || len(got.Rules) != 1 || got.Rules[0].Comment != "batch change" {
		t.Fatalf("batch edit lost: %v", err)
	}
}
