package rules

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// ErrPresetNotFound: no embedded or previously accepted preset has this id.
var ErrPresetNotFound = errors.New("preset not found")

// Catalog is the set of presets the service offers: the ones built in (rules/presets) and newer
// versions the user accepted, including those omitted from a newer build.
type Catalog struct {
	mu       sync.Mutex
	Embedded fs.FS  // <id>.txt files
	Dir      string // accepted updates, <id>.txt; "" for none
}

// List returns every preset, sorted by id.
func (c *Catalog) List() ([]Preset, error) {
	names, err := fs.Glob(c.Embedded, "*.txt")
	if err != nil {
		return nil, err
	}
	if c.Dir != "" {
		entries, err := os.ReadDir(c.Dir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		for _, e := range entries {
			name := e.Name()
			if !e.IsDir() && strings.HasSuffix(name, ".txt") && !slices.Contains(names, name) && ValidPresetID(strings.TrimSuffix(name, ".txt")) {
				names = append(names, name)
			}
		}
	}
	out := make([]Preset, 0, len(names))
	for _, n := range names {
		p, err := c.Get(strings.TrimSuffix(n, ".txt"))
		if errors.Is(err, ErrPresetNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", n, err)
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Preset) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

// Get returns the newest valid version of preset id.
func (c *Catalog) Get(id string) (Preset, error) {
	if !presetID.MatchString(id) {
		return Preset{}, ErrPresetNotFound
	}
	var p Preset
	b, err := fs.ReadFile(c.Embedded, id+".txt")
	if err == nil {
		p, err = ParsePreset(string(b))
		if err != nil {
			return Preset{}, err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Preset{}, err
	}
	if c.Dir != "" {
		b, err := os.ReadFile(filepath.Join(c.Dir, id+".txt")) // #nosec G304 -- id matched presetID
		if err == nil {
			if u, err := ParsePreset(string(b)); err == nil && u.ID == id &&
				(p.ID == "" || ComparePresetVersions(u.Version, p.Version) > 0) {
				p = u
			}
		}
	}
	if p.ID == "" {
		return Preset{}, ErrPresetNotFound
	}
	return p, nil
}

// Update stores a newer version of a known preset after checking every line.
func (c *Catalog) Update(id, content string) (Preset, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cur, err := c.Get(id)
	if err != nil {
		return Preset{}, err
	}
	p, err := ParsePreset(content)
	switch {
	case err != nil:
		return Preset{}, &PresetError{Msg: err.Error()}
	case p.ID != id:
		return Preset{}, &PresetError{Msg: fmt.Sprintf("the file is preset %q, not %q", p.ID, id)}
	case ComparePresetVersions(p.Version, cur.Version) <= 0:
		return Preset{}, &PresetError{Msg: fmt.Sprintf("version %s is not newer than %s", p.Version, cur.Version)}
	case c.Dir == "":
		return Preset{}, errors.New("no directory for preset updates")
	}
	if err := os.MkdirAll(c.Dir, 0o700); err != nil {
		return Preset{}, err
	}
	path := filepath.Join(c.Dir, id+".txt")
	if err := os.WriteFile(path+".tmp", []byte(content), 0o600); err != nil {
		return Preset{}, err
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		_ = os.Remove(path + ".tmp")
		return Preset{}, err
	}
	return p, nil
}

// PresetError is a rejected preset update.
type PresetError struct{ Msg string }

func (e *PresetError) Error() string { return e.Msg }
