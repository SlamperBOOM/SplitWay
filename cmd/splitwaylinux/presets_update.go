//go:build (linux && !android) || darwin

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"splitway/internal/ipc"
	"splitway/internal/rules"
)

const presetUpdateInterval = 24 * time.Hour

type presetIndexEntry struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

type presetCandidate struct {
	version, content string
}

// PresetUpdates describes the last validated index and offers newer than the local catalog.
type PresetUpdates struct {
	Checked     bool              `json:"checked"`
	Failed      bool              `json:"failed"`
	IndexFailed bool              `json:"indexFailed"`
	Rejected    []string          `json:"rejected,omitempty"`
	Published   []string          `json:"published"`
	Available   map[string]string `json:"available"`
}

type presetUpdateState struct {
	mu        sync.Mutex
	attempted time.Time
	cancel    context.CancelFunc
	done      chan struct{}
	index     map[string]presetIndexEntry
	offers    map[string]presetCandidate
	rejected  []string
	badIndex  bool
	manual    bool // the cached files came from an explicit catalog check
}

func (s updateSource) presetIndex(ctx context.Context) (map[string]presetIndexEntry, error) {
	b, err := s.get(ctx, s.presets+"index.json")
	if err != nil {
		return nil, err
	}
	var entries []presetIndexEntry
	if err = json.Unmarshal(b, &entries); err != nil || entries == nil {
		return nil, errors.New("invalid preset index")
	}
	index := make(map[string]presetIndexEntry, len(entries))
	for _, e := range entries {
		hash, err := hex.DecodeString(e.SHA256)
		_, numeric := rules.PresetVersionNumber(e.Version)
		if !rules.ValidPresetID(e.ID) || !numeric || err != nil || len(hash) != sha256.Size || index[e.ID].ID != "" {
			return nil, errors.New("invalid preset index entry")
		}
		index[e.ID] = e
	}
	return index, nil
}

func (s updateSource) presetDownload(ctx context.Context, e presetIndexEntry) (presetCandidate, error) {
	b, err := s.get(ctx, s.presets+e.ID+".txt")
	if err != nil {
		return presetCandidate{}, err
	}
	sum := sha256.Sum256(b)
	expected, _ := hex.DecodeString(e.SHA256)
	if !slices.Equal(sum[:], expected) || !utf8.Valid(b) {
		return presetCandidate{}, errors.New("invalid preset file")
	}
	p, err := rules.ParsePreset(string(b))
	if err != nil || p.ID != e.ID || p.Version != e.Version {
		return presetCandidate{}, errors.New("preset file does not match the index")
	}
	return presetCandidate{version: p.Version, content: string(b)}, nil
}

func (s *presetUpdateState) check(ctx context.Context, source updateSource, now time.Time, known []ipc.PresetInfo, enabled func() bool) PresetUpdates {
	return s.refresh(ctx, source, now, known, enabled, false)
}

// A manual check bypasses the interval. Concurrent callers share the in-flight download.
// The consent switch governs background requests, not a click in the catalog.
func (s *presetUpdateState) refresh(ctx context.Context, source updateSource, now time.Time, known []ipc.PresetInfo, enabled func() bool, manual bool) PresetUpdates {
	allowed := manual || enabled()
	s.mu.Lock()
	if done := s.done; done != nil {
		s.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			return PresetUpdates{}
		}
	} else if !allowed || (!manual && now.Before(s.attempted.Add(presetUpdateInterval))) {
		s.mu.Unlock()
	} else {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		s.cancel = cancel
		s.done = make(chan struct{})
		s.mu.Unlock()
		if (manual || enabled()) && ctx.Err() == nil {
			index, err := source.presetIndex(ctx)
			var rejected []string
			offers := make(map[string]presetCandidate)
			if err == nil {
				for _, p := range known {
					if e, ok := index[p.ID]; ok && rules.ComparePresetVersions(e.Version, p.Version) > 0 {
						if candidate, err := source.presetDownload(ctx, e); err == nil {
							offers[p.ID] = candidate
						} else {
							rejected = append(rejected, p.ID)
						}
					}
				}
			}
			s.mu.Lock()
			if index != nil && !errors.Is(ctx.Err(), context.Canceled) {
				s.index = index
			}
			if !errors.Is(ctx.Err(), context.Canceled) {
				s.attempted = now
				s.manual = manual
				s.offers = offers
				s.rejected, s.badIndex = rejected, err != nil
			}
			s.mu.Unlock()
		}
		s.mu.Lock()
		cancel()
		close(s.done)
		s.done, s.cancel = nil, nil
		s.mu.Unlock()
	}
	return s.result(known, manual || (allowed && enabled()))
}

func (s *presetUpdateState) result(known []ipc.PresetInfo, allowAutomatic bool) PresetUpdates {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !allowAutomatic && !s.manual {
		return PresetUpdates{}
	}
	result := PresetUpdates{
		Checked:     s.index != nil,
		Failed:      s.badIndex || len(s.rejected) > 0,
		Rejected:    slices.Clone(s.rejected),
		IndexFailed: s.badIndex,
		Published:   slices.Sorted(maps.Keys(s.index)),
		Available:   make(map[string]string),
	}
	// An empty validated index must reach the UI as [] rather than a missing field.
	if result.Checked && result.Published == nil {
		result.Published = []string{}
	}
	for _, p := range known {
		if c, ok := s.offers[p.ID]; ok && rules.ComparePresetVersions(c.version, p.Version) > 0 {
			result.Available[p.ID] = c.version
		}
	}
	return result
}

func (s *presetUpdateState) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
}

func (v *VPN) presetConsent() bool {
	set, err := v.GetSettings()
	return err == nil && set.PresetUpdates
}

// CheckPresetUpdates runs when Rules becomes visible.
func (v *VPN) CheckPresetUpdates() (PresetUpdates, error) {
	known, err := v.ListPresets()
	if err != nil {
		return PresetUpdates{}, err
	}
	return v.presetUpdates.check(v.context(), githubUpdates, time.Now(), known, v.presetConsent), nil
}

// CheckPresetUpdatesNow refreshes all local presets without changing the automatic setting.
func (v *VPN) CheckPresetUpdatesNow() (PresetUpdates, error) {
	known, err := v.ListPresets()
	if err != nil {
		return PresetUpdates{}, err
	}
	return v.presetUpdates.refresh(v.context(), githubUpdates, time.Now(), known, v.presetConsent, true), nil
}

// SavePresetUpdate only saves a previously verified file. It makes no network request.
func (v *VPN) SavePresetUpdate(id, version string) error {
	v.presetUpdates.mu.Lock()
	candidate, ok := v.presetUpdates.offers[id]
	manual := v.presetUpdates.manual
	v.presetUpdates.mu.Unlock()
	if !manual && !v.presetConsent() {
		return errors.New("preset updates are disabled")
	}
	if !ok || candidate.version != version {
		return fmt.Errorf("preset update is no longer available")
	}
	return v.call("rules.presets.update", ipc.PresetUpdateParams{PresetID: id, Content: candidate.content}, nil)
}
