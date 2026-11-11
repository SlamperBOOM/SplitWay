package store

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

type doc struct {
	Name string `json:"name"`
}

func TestSaveLoadRoundTrip(t *testing.T) {
	s := New(t.TempDir())
	if found, err := s.Load("profiles", 1, &doc{}); found || err != nil {
		t.Fatalf("missing file: found=%v err=%v", found, err)
	}
	if err := s.Save("profiles", 1, doc{Name: "a"}); err != nil {
		t.Fatal(err)
	}
	var d doc
	if found, err := s.Load("profiles", 1, &d); !found || err != nil || d.Name != "a" {
		t.Fatalf("Load = %+v found=%v err=%v", d, found, err)
	}
	raw, _ := os.ReadFile(filepath.Join(s.Dir, "profiles.json"))
	if !strings.Contains(string(raw), `"schemaVersion": 1`) {
		t.Fatalf("schemaVersion missing: %s", raw)
	}
}

func TestAtomicWriteLeavesNoTemp(t *testing.T) {
	s := New(t.TempDir())
	for i := range 3 {
		if err := s.Save("x", 1, doc{Name: string(rune('a' + i))}); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(s.Dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp") {
			t.Fatalf("temp file left: %s", e.Name())
		}
	}
}

func TestFailedSaveKeepsPrevious(t *testing.T) {
	s := New(t.TempDir())
	if err := s.Save("x", 1, doc{Name: "keep"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Save("x", 1, map[string]any{"bad": make(chan int)}); err == nil {
		t.Fatal("unmarshalable value saved")
	}
	var d doc
	if _, err := s.Load("x", 1, &d); err != nil || d.Name != "keep" {
		t.Fatalf("previous version lost: %+v %v", d, err)
	}
}

func TestFutureVersionRejected(t *testing.T) {
	s := New(t.TempDir())
	if err := s.Save("x", 3, doc{Name: "new"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load("x", 2, &doc{}); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("err = %v, want ErrUnsupportedVersion", err)
	}
}

func TestCorruptFileFallsBackToPrevious(t *testing.T) {
	s := New(t.TempDir())
	_ = s.Save("x", 1, doc{Name: "v1"})
	_ = s.Save("x", 1, doc{Name: "v2"})
	if err := os.WriteFile(filepath.Join(s.Dir, "x.json"), []byte("{trunc"), 0o600); err != nil {
		t.Fatal(err)
	}
	var d doc
	found, err := s.Load("x", 1, &d)
	if !found || err != nil || d.Name != "v1" {
		t.Fatalf("got %+v found=%v err=%v, want previous version v1", d, found, err)
	}
	// Both copies corrupt: error, never silent empty data.
	_ = os.WriteFile(filepath.Join(s.Dir, "x.json.bak"), []byte("{"), 0o600)
	if _, err := s.Load("x", 1, &doc{}); err == nil {
		t.Fatal("corrupt store loaded without error")
	}
}

func TestBadName(t *testing.T) {
	s := New(t.TempDir())
	for _, n := range []string{"", "../x", `a\b`, "a/b"} {
		if err := s.Save(n, 1, doc{}); err == nil {
			t.Fatalf("name %q accepted", n)
		}
	}
}

func TestNewID(t *testing.T) {
	re := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	a, b := NewID(), NewID()
	if !re.MatchString(a) || a == b {
		t.Fatalf("ids %q %q", a, b)
	}
}
