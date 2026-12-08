package profile

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 004 plan D6: after the conversion, profiles on a policy that no longer exists get no policy.
func TestClearUnknownPolicies(t *testing.T) {
	r, dir := newRepo(t)
	content, _ := readSample(t, filepath.Join(testdata, "profiles/valid/awg-basic.conf"))
	a, _ := r.Import(content, "A.conf")
	b, _ := r.Import(content, "B.conf")
	c, _ := r.Import(content, "C.conf")
	keep, gone := "pol-1", "pol-gone"
	_, _ = r.Update(a.ID, Update{PolicyID: &keep})
	r.PolicyExists = nil // the store was hand-edited: let the test put a missing ID in place
	_, _ = r.Update(b.ID, Update{PolicyID: &gone})
	exists := func(id string) bool { return id == "pol-1" }

	n, err := r.ClearUnknownPolicies(exists)
	if err != nil || n != 1 {
		t.Fatalf("cleared %d, %v", n, err)
	}
	for id, want := range map[string]string{a.ID: "pol-1", b.ID: "", c.ID: ""} {
		if p, _ := r.Get(id); p.PolicyID != want {
			t.Errorf("%s: policy %q, want %q", p.Name, p.PolicyID, want)
		}
	}

	// Nothing to clear: the document is not written again.
	doc := filepath.Join(dir, "profiles.json")
	before, _ := os.Stat(doc)
	time.Sleep(20 * time.Millisecond)
	if n, err := r.ClearUnknownPolicies(exists); err != nil || n != 0 {
		t.Fatalf("second run cleared %d, %v", n, err)
	}
	if after, _ := os.Stat(doc); !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("profiles saved although nothing changed")
	}
}
