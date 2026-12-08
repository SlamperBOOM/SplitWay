package policy

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"splitway/internal/rules"
	"splitway/internal/store"
)

func copyFixture(t *testing.T, from, dir string, names ...string) {
	t.Helper()
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join("testdata", from, n)) // #nosec G304 -- test fixture
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, n), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

type envelope[T any] struct {
	SchemaVersion int `json:"schemaVersion"`
	Data          T   `json:"data"`
}

func readEnvelope[T any](t *testing.T, path string) envelope[T] {
	t.Helper()
	b, err := os.ReadFile(path) // #nosec G304 -- test file
	if err != nil {
		t.Fatal(err)
	}
	var e envelope[T]
	if err := json.Unmarshal(b, &e); err != nil {
		t.Fatal(err)
	}
	return e
}

// 004 US3 / plan D6: version-1 documents are converted once into the one-list shape.
func TestConvertV1(t *testing.T) {
	dir := t.TempDir()
	copyFixture(t, "v1", dir, "policies.json", "rulelists.json")
	r := &Repo{Store: store.New(dir)}

	ps, err := r.ListPolicies()
	if err != nil {
		t.Fatal(err)
	}
	ls, err := r.Lists()
	if err != nil {
		t.Fatal(err)
	}

	wantP := readEnvelope[[]Policy](t, filepath.Join("testdata", "expected-v2", "policies.json")).Data
	wantL := readEnvelope[[]rules.List](t, filepath.Join("testdata", "expected-v2", "rulelists.json")).Data
	// The copy of the shared list gets a fresh ID: put it in place of the placeholder.
	copyID := ""
	for _, p := range ps {
		if p.ID == "shared" {
			copyID = p.ListID
		}
	}
	if copyID == "" || copyID == "b1" || strings.HasPrefix(copyID, "w") {
		t.Fatalf("shared policy list %q", copyID)
	}
	for i := range wantP {
		if wantP[i].ListID == "COPY" {
			wantP[i].ListID = copyID
		}
	}
	for i := range wantL {
		if wantL[i].ID == "COPY" {
			wantL[i].ID = copyID
		}
	}
	if !reflect.DeepEqual(ps, wantP) {
		t.Errorf("policies\n got %+v\nwant %+v", ps, wantP)
	}
	if !reflect.DeepEqual(ls, wantL) {
		t.Errorf("lists\n got %+v\nwant %+v", ls, wantL)
	}
	for _, n := range []string{"policies.json", "rulelists.json"} {
		if v := readEnvelope[json.RawMessage](t, filepath.Join(dir, n)).SchemaVersion; v != 2 {
			t.Errorf("%s saved as version %d", n, v)
		}
	}

	// A second load reads version 2 and converts nothing (the copy keeps its ID).
	again := &Repo{Store: store.New(dir)}
	ps2, err := again.ListPolicies()
	if err != nil || !reflect.DeepEqual(ps2, ps) {
		t.Fatalf("second load %+v, %v", ps2, err)
	}
}

func TestConvertRefusesNewer(t *testing.T) {
	st := store.New(t.TempDir())
	if err := st.Save(policiesDoc, 3, []Policy{}); err != nil {
		t.Fatal(err)
	}
	if _, err := (&Repo{Store: st}).ListPolicies(); !errors.Is(err, store.ErrUnsupportedVersion) {
		t.Fatalf("got %v", err)
	}
}
