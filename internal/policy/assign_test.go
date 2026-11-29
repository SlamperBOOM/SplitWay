package policy

import (
	"testing"

	"customvpnclient/internal/rules"
	"customvpnclient/internal/store"
)

// Two profiles use two policies with different modes over one shared rule list: an edit of the
// list reaches both plans, and deleting one policy keeps the list the other still uses.
func TestTwoPoliciesShareAList(t *testing.T) {
	repo := &Repo{Store: store.New(t.TempDir())}
	defID, err := repo.EnsureDefault()
	if err != nil {
		t.Fatal(err)
	}
	def, _ := repo.Get(defID)
	def.Mode = rules.Blacklist
	if def, err = repo.SavePolicy(def); err != nil {
		t.Fatal(err)
	}
	wl, err := repo.SaveList(rules.List{Name: "Work whitelist"})
	if err != nil {
		t.Fatal(err)
	}
	// The second policy reuses the default policy's blacklist as its own blacklist.
	work := New("", "Work", def.BlacklistListID, wl.ID)
	work.Mode = rules.Whitelist
	if work, err = repo.SavePolicy(work); err != nil {
		t.Fatal(err)
	}

	shared, _ := repo.GetList(def.BlacklistListID)
	shared.Rules = []rules.Rule{{Kind: rules.IP, Value: "203.0.113.7"}}
	if _, err := repo.SaveList(shared); err != nil {
		t.Fatal(err)
	}
	wlRules := []rules.Rule{{Kind: rules.CIDR, Value: "198.51.100.0/24"}}
	wl.Rules = wlRules
	if _, err := repo.SaveList(wl); err != nil {
		t.Fatal(err)
	}

	plan := func(p Policy) Plan {
		got, err := repo.Get(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		l, err := repo.GetList(got.ActiveListID())
		if err != nil {
			t.Fatal(err)
		}
		return BuildPlan(got, l.Rules, nil)
	}
	if p := plan(def); p.Mode != rules.Blacklist || len(p.Prefixes) != 1 || p.Prefixes[0].String() != "203.0.113.7/32" {
		t.Fatalf("default plan %+v", p)
	}
	if p := plan(work); p.Mode != rules.Whitelist || len(p.Prefixes) != 1 || p.Prefixes[0].String() != "198.51.100.0/24" {
		t.Fatalf("work plan %+v", p)
	}
	// Switching the work policy to blacklist uses the shared list.
	work.Mode = rules.Blacklist
	if _, err := repo.SavePolicy(work); err != nil {
		t.Fatal(err)
	}
	if p := plan(work); len(p.Prefixes) != 1 || p.Prefixes[0].String() != "203.0.113.7/32" {
		t.Fatalf("work plan on the shared list %+v", p)
	}

	if err := repo.DeletePolicy(work.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetList(def.BlacklistListID); err != nil {
		t.Fatal("shared list deleted with the policy that reused it")
	}
	if _, err := repo.GetList(wl.ID); err == nil {
		t.Fatal("list used only by the deleted policy kept")
	}
}
