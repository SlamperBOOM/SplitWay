package ipc

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"sync"

	"errors"
	"splitway/internal/policy"

	"splitway/internal/rules"
)

// CodePresetInvalid: a preset update failed to parse or is not newer (feature 003 contract).
const CodePresetInvalid = "PRESET_INVALID"

// CodePresetStale requires the user to confirm a new preview.
const CodePresetStale = "PRESET_STALE"

// PresetCatalog is what the rules.presets.* handlers need (rules.Catalog in production).
type PresetCatalog interface {
	List() ([]rules.Preset, error)
	Get(id string) (rules.Preset, error)
	Update(id, content string) (rules.Preset, error)
}

// PresetInfo is one entry of rules.presets.list: the preset without its rules.
type PresetInfo struct {
	rules.Preset
	RuleCount int `json:"ruleCount"`
}

// PresetApplyParams are the params of rules.presets.apply.
type PresetApplyParams struct {
	ListID   string `json:"listId"`
	PresetID string `json:"presetId"`
	Revision string `json:"revision,omitempty"`
}

// Validate requires both ids.
func (p *PresetApplyParams) Validate() error {
	if p.ListID == "" || p.PresetID == "" {
		return errors.New("listId and presetId are required")
	}
	return nil
}

// PresetApplyResult is the saved list and what changed in it.
type PresetApplyResult struct {
	List rules.List `json:"list"`
	rules.ApplyResult
}

// PresetUpdateParams are the params of rules.presets.update.
type PresetUpdateParams struct {
	PresetID string `json:"presetId"`
	Content  string `json:"content"`
}

// Validate requires the id and content.
func (p *PresetUpdateParams) Validate() error {
	if p.PresetID == "" || p.Content == "" {
		return errors.New("presetId and content are required")
	}
	return nil
}

// PresetUpdateResult is the version now in use.
type PresetUpdateResult struct {
	Version string `json:"version"`
}

// RegisterPresets adds rules.presets.list, rules.presets.apply and rules.presets.update (US5).
// changed runs after a list is saved, so a connected session applies it live (FR-011 of 001).
func RegisterPresets(r *Router, cat PresetCatalog, svc interface {
	GetList(string) (rules.List, error)
	SaveListIfUnchanged(rules.List, rules.List) (rules.List, error)
	Lists() ([]rules.List, error)
	EditLists(func([]rules.List) (bool, error)) error
}, changed func()) {
	var catalogUpdate sync.Mutex
	Register(r, "rules.presets.list", func(context.Context, Empty) ([]PresetInfo, error) {
		ps, err := cat.List()
		if err != nil {
			return nil, err
		}
		out := make([]PresetInfo, len(ps))
		for i, p := range ps {
			out[i] = PresetInfo{Preset: p, RuleCount: len(p.Rules)}
		}
		return out, nil
	})
	Register(r, "rules.presets.preview", func(_ context.Context, p PresetApplyParams) (PresetPreview, error) {
		pre, err := cat.Get(p.PresetID)
		if err != nil {
			return PresetPreview{}, presetErr(err)
		}
		l, err := svc.GetList(p.ListID)
		if err != nil {
			return PresetPreview{}, policyErr(err)
		}
		if !slices.ContainsFunc(l.Rules, func(rule rules.Rule) bool { return rule.Source == pre.ID }) {
			return PresetPreview{}, nil
		}
		next, result, err := rules.ApplyPreset(l, pre)
		if err != nil {
			return PresetPreview{}, Errorf(CodeRuleInvalid, "%v", err)
		}
		revision, err := presetRevision(l, pre.Version)
		if err != nil {
			return PresetPreview{}, err
		}
		return PresetPreview{
			ApplyResult: result, Version: pre.Version, Revision: revision, Changed: presetGroupChanged(l, next, pre.ID),
		}, nil
	})
	apply := func(p PresetApplyParams) (PresetApplyResult, error) {
		catalogUpdate.Lock()
		defer catalogUpdate.Unlock()
		pre, err := cat.Get(p.PresetID)
		if err != nil {
			return PresetApplyResult{}, presetErr(err)
		}
		l, err := svc.GetList(p.ListID)
		if err != nil {
			return PresetApplyResult{}, policyErr(err)
		}
		if p.Revision != "" {
			revision, err := presetRevision(l, pre.Version)
			if err != nil {
				return PresetApplyResult{}, err
			}
			if revision != p.Revision {
				return PresetApplyResult{}, Errorf(CodePresetStale, "the preset or policy changed")
			}
		}
		next, res, err := rules.ApplyPreset(l, pre)
		if err != nil {
			return PresetApplyResult{}, Errorf(CodeRuleInvalid, "%v", err)
		}
		if next, err = svc.SaveListIfUnchanged(next, l); err != nil {
			if errors.Is(err, policy.ErrListChanged) {
				return PresetApplyResult{}, Errorf(CodePresetStale, "the policy changed")
			}
			return PresetApplyResult{}, policyErr(err)
		}
		return PresetApplyResult{List: next, ApplyResult: res}, nil
	}
	Register(r, "rules.presets.apply", func(_ context.Context, p PresetApplyParams) (PresetApplyResult, error) {
		result, err := apply(p)
		if err == nil {
			changed()
		}
		return result, err
	})
	Register(r, "rules.presets.update", func(_ context.Context, p PresetUpdateParams) (PresetUpdateResult, error) {
		catalogUpdate.Lock()
		defer catalogUpdate.Unlock()
		pre, err := cat.Update(p.PresetID, p.Content)
		if err != nil {
			return PresetUpdateResult{}, presetErr(err)
		}
		return PresetUpdateResult{Version: pre.Version}, nil
	})
	// Rebuild pending previews from local data when opening the catalog. A saved
	// preset can differ from its attached rules even after a client restart.
	Register(r, "rules.presets.pending", func(context.Context, Empty) (map[string]PresetBatchPreview, error) {
		lists, err := svc.Lists()
		if err != nil {
			return nil, policyErr(err)
		}
		presets, err := cat.List()
		if err != nil {
			return nil, presetErr(err)
		}
		pending := make(map[string]PresetBatchPreview)
		for _, preset := range presets {
			preview, err := planPresetBatch(lists, preset, "")
			if err != nil {
				return nil, err
			}
			if len(preview.Policies) > 0 {
				pending[preset.ID] = preview
			}
		}
		return pending, nil
	})
	Register(r, "rules.presets.previewAll", func(_ context.Context, p PresetBatchParams) (PresetBatchPreview, error) {
		preset, err := cat.Get(p.PresetID)
		if err != nil {
			return PresetBatchPreview{}, presetErr(err)
		}
		lists, err := svc.Lists()
		if err != nil {
			return PresetBatchPreview{}, policyErr(err)
		}
		preview, err := planPresetBatch(lists, preset, "")
		return preview, err
	})
	Register(r, "rules.presets.applyAll", func(_ context.Context, p PresetBatchParams) (Empty, error) {
		if p.Revision == "" {
			return Empty{}, Errorf(CodeBadRequest, "a preset preview is required")
		}
		var applied bool
		err := func() error {
			catalogUpdate.Lock()
			defer catalogUpdate.Unlock()
			preset, err := cat.Get(p.PresetID)
			if err != nil {
				return presetErr(err)
			}
			return svc.EditLists(func(lists []rules.List) (bool, error) {
				preview, err := planPresetBatch(lists, preset, p.Revision)
				applied = len(preview.Policies) > 0
				return applied, err
			})
		}()
		if err != nil {
			return Empty{}, policyErr(err)
		}
		if applied {
			changed()
		}
		return Empty{}, nil
	})
}

func presetGroupChanged(before, after rules.List, id string) bool {
	group := func(list rules.List) []rules.Rule {
		out := slices.Clone(list.Rules)
		return slices.DeleteFunc(out, func(rule rules.Rule) bool { return rule.Source != id })
	}
	return !slices.Equal(group(before), group(after))
}

type PresetBatchParams struct {
	PresetID string `json:"presetId"`
	Revision string `json:"revision,omitempty"`
}

type PresetPolicyChange struct {
	Name string `json:"name"`
	rules.ApplyResult
}

type PresetBatchPreview struct {
	Version  string               `json:"version"`
	Revision string               `json:"revision"`
	Policies []PresetPolicyChange `json:"policies"`
}

// planPresetBatch includes every attached list in the revision, even if its rules are current.
// Confirmation edits the service's private copy only after verifying the entire revision.
func planPresetBatch(lists []rules.List, preset rules.Preset, confirm string) (PresetBatchPreview, error) {
	preview := PresetBatchPreview{Version: preset.Version, Policies: []PresetPolicyChange{}}
	hash := sha256.New()
	hash.Write([]byte(preset.ID + "\x00" + preset.Version + "\x00"))
	replacements := make(map[int]rules.List)
	for i, list := range lists {
		if !slices.ContainsFunc(list.Rules, func(rule rules.Rule) bool { return rule.Source == preset.ID }) {
			continue
		}
		revision, err := presetRevision(list, preset.Version)
		if err != nil {
			return PresetBatchPreview{}, err
		}
		hash.Write([]byte(revision))
		next, delta, err := rules.ApplyPreset(list, preset)
		if err != nil {
			return PresetBatchPreview{}, Errorf(CodeRuleInvalid, "%s: %v", list.Name, err)
		}
		if presetGroupChanged(list, next, preset.ID) {
			preview.Policies = append(preview.Policies, PresetPolicyChange{Name: list.Name, ApplyResult: delta})
			replacements[i] = next
		}
	}
	preview.Revision = fmt.Sprintf("%x", hash.Sum(nil))
	if confirm != "" {
		if preview.Revision != confirm {
			return PresetBatchPreview{}, Errorf(CodePresetStale, "the preset or its policies changed")
		}
		for i, replacement := range replacements {
			lists[i] = replacement
		}
	}
	return preview, nil
}

func presetErr(err error) error {
	var inv *rules.PresetError
	switch {
	case errors.Is(err, rules.ErrPresetNotFound):
		return Errorf(CodeNotFound, "preset not found")
	case errors.As(err, &inv):
		return Errorf(CodePresetInvalid, "%s", inv.Msg)
	}
	return err
}

var _ PresetCatalog = (*rules.Catalog)(nil)

// PresetPreview describes the effect on one policy and identifies the state it used.
type PresetPreview struct {
	rules.ApplyResult
	Version  string `json:"version"`
	Revision string `json:"revision"`
	Changed  bool   `json:"changed"`
}

func presetRevision(l rules.List, version string) (string, error) {
	b, err := json.Marshal(l)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(append(b, version...))), nil
}
