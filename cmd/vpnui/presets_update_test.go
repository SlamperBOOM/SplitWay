package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"splitway/internal/ipc"
	"splitway/internal/rules"
)

const samplePreset = "# id: demo\n# name: Demo\n# mode: blacklist\n# version: %s\n# source: test\n%s\n"

func TestPresetUpdates(t *testing.T) {
	var version, fileVersion, line string
	var wrongHash, missing, indexError, fileMissing bool
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		content := fmt.Sprintf(samplePreset, fileVersion, line)
		switch r.URL.Path {
		case "/index.json":
			if indexError {
				_, _ = fmt.Fprint(w, "null")
				return
			}
			if missing {
				_, _ = fmt.Fprint(w, "[]")
				return
			}
			sum := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
			if wrongHash {
				sum = strings.Repeat("0", 64)
			}
			_ = json.NewEncoder(w).Encode([]map[string]string{{"id": "demo", "version": version, "sha256": sum}})
		case "/demo.txt":
			if fileMissing {
				http.NotFound(w, r)
				return
			}
			_, _ = fmt.Fprint(w, content)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	source := newUpdateSource("", server.URL+"/")
	known := []ipc.PresetInfo{{Preset: rules.Preset{ID: "demo", Version: "1"}}}
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	var state presetUpdateState
	check := func(s *presetUpdateState, on bool) PresetUpdates {
		return s.check(t.Context(), source, now, known, func() bool { return on })
	}
	check(&state, false)
	if requests != 0 {
		t.Fatal("request without consent")
	}
	version, fileVersion, line = "2", "2", "example.com"
	if got := check(&state, true); got.Available["demo"] != "2" {
		t.Fatalf("first: %+v", got)
	}
	version, fileVersion = "3", "3"
	now = now.Add(24*time.Hour - time.Nanosecond)
	if got := check(&state, true); got.Available["demo"] != "2" || requests != 2 {
		t.Fatalf("cache: %+v, requests=%d", got, requests)
	}
	known[0].Version = "2"
	if got := check(&state, true); len(got.Available) != 0 {
		t.Fatalf("saved candidate: %+v", got)
	}
	now = now.Add(time.Nanosecond)
	if got := check(&state, true); got.Available["demo"] != "3" || requests != 4 {
		t.Fatalf("expected preset refresh at 24h: %+v, requests=%d", got, requests)
	}
	var restarted presetUpdateState
	if got := check(&restarted, true); got.Available["demo"] != "3" {
		t.Fatalf("second publication: %+v", got)
	}
	known[0].Version = "3"
	if got := check(&presetUpdateState{}, true); len(got.Available) != 0 {
		t.Fatalf("old version: %+v", got)
	}
	version, fileVersion = "4", "5"
	if got := check(&presetUpdateState{}, true); len(got.Available) != 0 {
		t.Fatalf("version mismatch: %+v", got)
	}
	fileVersion, wrongHash = "4", true
	if got := check(&presetUpdateState{}, true); len(got.Available) != 0 {
		t.Fatalf("hash mismatch: %+v", got)
	}
	wrongHash, line = false, "not a rule here"
	if got := check(&presetUpdateState{}, true); len(got.Available) != 0 {
		t.Fatalf("bad rule: %+v", got)
	}
	line, fileMissing = "example.com", true
	if got := check(&presetUpdateState{}, true); len(got.Available) != 0 || len(got.Published) != 1 || got.Published[0] != "demo" {
		t.Fatalf("listed file missing: %+v", got)
	}
	missing = true
	var removed presetUpdateState
	if got := check(&removed, true); !got.Checked || len(got.Published) != 0 {
		t.Fatalf("withdrawn: %+v", got)
	}
	indexError = true
	if got := check(&presetUpdateState{}, true); got.Checked {
		t.Fatalf("invalid index: %+v", got)
	}
	now = now.Add(24 * time.Hour)
	if got := check(&removed, true); !got.Checked || len(got.Published) != 0 {
		t.Fatalf("last valid index lost: %+v", got)
	}
}
