package policy

import (
	"testing"

	"customvpnclient/internal/rules"
	"customvpnclient/internal/store"
)

func TestEnsureDefault(t *testing.T) {
	r := &Repo{Store: store.New(t.TempDir())}
	id, err := r.EnsureDefault()
	if err != nil {
		t.Fatal(err)
	}
	again, err := r.EnsureDefault()
	if err != nil || again != id {
		t.Fatalf("second call created another policy: %q vs %q (%v)", again, id, err)
	}
	p, err := r.Get(id)
	if err != nil || p.Mode != rules.Off || !p.AllowLocalNetwork || p.Validate() != nil {
		t.Fatalf("default policy %+v, %v", p, err)
	}
	var lists []rules.List
	if _, err := r.Store.Load("rulelists", 1, &lists); err != nil || len(lists) != 2 {
		t.Fatalf("lists %v, %v", lists, err)
	}
}
