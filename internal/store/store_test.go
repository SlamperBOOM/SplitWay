package store

import (
	"encoding/json"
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

func TestPublishRestoreSwitchAndRestart(t *testing.T) {
	for _, fail := range []string{"stage", "commit", "cleanup", "none"} {
		t.Run(fail, func(t *testing.T) {
			dir := t.TempDir()
			st := New(dir)
			keys := &Secrets{Dir: filepath.Join(dir, "secrets"), P: xorProtector{}}
			old, err := keys.Put(map[string]string{"value": "old"})
			if err != nil {
				t.Fatal(err)
			}
			if err := st.Save("profiles", 1, doc{Name: old}); err != nil {
				t.Fatal(err)
			}
			next := NewID()
			added := map[string]map[string]string{next: {"value": "new"}}
			failure := errors.New("injected failure")
			build := func(stage *Store) error {
				if err := stage.Save("profiles", 1, doc{Name: next}); err != nil {
					return err
				}
				if fail == "stage" {
					return failure
				}
				for _, name := range []string{"policies", "rulelists", "settings"} {
					if err := stage.Save(name, 1, doc{}); err != nil {
						return err
					}
				}
				return nil
			}
			commit := func(path string, data []byte) error {
				if fail == "commit" {
					return failure
				}
				if err := writeAtomic(path, data, false); err != nil {
					return err
				}
				// Temporarily make the retired blob impossible to remove.
				if fail == "cleanup" {
					p, _ := keys.path(old)
					if err := os.Remove(p); err != nil {
						t.Fatal(err)
					}
					if err := os.MkdirAll(filepath.Join(p, "busy"), 0o700); err != nil {
						t.Fatal(err)
					}
				}
				return nil
			}
			err = st.publishRestore(keys, added, []string{old}, build, commit)
			wantRef, wantValue, gone := next, "new", old
			if fail == "stage" || fail == "commit" {
				if !errors.Is(err, failure) {
					t.Fatalf("expected failure, got %v", err)
				}
				wantRef, wantValue, gone = old, "old", next
			} else if err != nil {
				t.Fatal(err)
			}
			reopened := New(dir)
			var got doc
			if ok, err := reopened.Load("profiles", 1, &got); !ok || err != nil || got.Name != wantRef {
				t.Fatalf("wrong generation %+v %v", got, err)
			}
			if fail == "cleanup" {
				if err := reopened.RecoverRestore(keys); err == nil {
					t.Fatal("cleanup failure lost")
				}
				p, _ := keys.path(old)
				if err := os.Remove(filepath.Join(p, "busy")); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if err := reopened.RecoverRestore(keys); err != nil {
					t.Fatal(err)
				}
			}
			if data, err := keys.Get(wantRef); err != nil || data["value"] != wantValue {
				t.Fatal("committed key unreadable")
			}
			if _, err := keys.Get(gone); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("obsolete key: %v", err)
			}
			if err := reopened.Save("profiles", 1, doc{Name: "later"}); err != nil {
				t.Fatal(err)
			}
			if _, err := New(dir).Load("profiles", 1, &got); err != nil || got.Name != "later" {
				t.Fatal("ordinary save lost")
			}
		})
	}
}

func TestRecoverRestoreInterruptedBeforeSwitch(t *testing.T) {
	dir := t.TempDir()
	keys := &Secrets{Dir: filepath.Join(dir, "secrets"), P: xorProtector{}}
	keep, err := keys.Put(map[string]string{"value": "old"})
	if err != nil {
		t.Fatal(err)
	}
	if err := New(dir).Save("profiles", 1, doc{Name: keep}); err != nil {
		t.Fatal(err)
	}
	abandoned, err := keys.Put(map[string]string{"value": "staged"})
	if err != nil {
		t.Fatal(err)
	}
	j := restoreJournal{Next: NewID(), Added: []string{abandoned}, Retired: []string{keep}}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, journalFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	stageDir := New(dir).snapshotDir(j.Next)
	if err := New(stageDir).Save("profiles", 1, doc{Name: abandoned}); err != nil {
		t.Fatal(err)
	}
	temps := []string{filepath.Join(dir, currentFile+".123.tmp"), filepath.Join(keys.Dir, abandoned+".bin.456.tmp")}
	for _, path := range temps {
		if err := os.WriteFile(path, []byte("partial"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	st := New(dir)
	if err := st.RecoverRestore(keys); err != nil {
		t.Fatal(err)
	}
	var d doc
	if ok, err := st.Load("profiles", 1, &d); !ok || err != nil || d.Name != keep {
		t.Fatal("old state missing")
	}
	if _, err := keys.Get(keep); err != nil {
		t.Fatal(err)
	}
	if _, err := keys.Get(abandoned); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("new key left after interruption %v", err)
	}
	for _, path := range append(temps, stageDir, filepath.Join(dir, journalFile)) {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("interrupted restore left %s", path)
		}
	}
}

func TestSnapshotPointerNeverFallsBackToLegacy(t *testing.T) {
	st := New(t.TempDir())
	if err := st.Save("profiles", 1, doc{Name: "stale"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../outside", NewID()} {
		if err := os.WriteFile(filepath.Join(st.Dir, currentFile), []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Load("profiles", 1, &doc{}); err == nil {
			t.Fatal("missing or invalid generation silently accepted")
		}
	}
}
