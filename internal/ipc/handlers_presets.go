package ipc

import (
	"context"
	"errors"

	"customvpnclient/internal/rules"
)

// CodePresetInvalid: a preset update failed to parse or is not newer (feature 003 contract).
const CodePresetInvalid = "PRESET_INVALID"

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
func RegisterPresets(r *Router, cat PresetCatalog, svc PolicyService, changed func()) {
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
	Register(r, "rules.presets.apply", func(_ context.Context, p PresetApplyParams) (PresetApplyResult, error) {
		pre, err := cat.Get(p.PresetID)
		if err != nil {
			return PresetApplyResult{}, presetErr(err)
		}
		l, err := svc.GetList(p.ListID)
		if err != nil {
			return PresetApplyResult{}, policyErr(err)
		}
		l, res, err := rules.ApplyPreset(l, pre)
		if err != nil {
			return PresetApplyResult{}, Errorf(CodeRuleInvalid, "%v", err)
		}
		if l, err = svc.SaveList(l); err != nil {
			return PresetApplyResult{}, policyErr(err)
		}
		changed()
		return PresetApplyResult{List: l, ApplyResult: res}, nil
	})
	Register(r, "rules.presets.update", func(_ context.Context, p PresetUpdateParams) (PresetUpdateResult, error) {
		pre, err := cat.Update(p.PresetID, p.Content)
		if err != nil {
			return PresetUpdateResult{}, presetErr(err)
		}
		return PresetUpdateResult{Version: pre.Version}, nil
	})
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
