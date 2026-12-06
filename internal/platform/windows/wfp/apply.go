package wfp

import (
	"errors"
	"fmt"

	"github.com/tailscale/wf"
	win "golang.org/x/sys/windows"

	"customvpnclient/internal/platform/windows"
)

// Fixed IDs so cleanup finds this app's objects after a crash and never touches others'.
var (
	providerID = wf.ProviderID{Data1: 0x6f1d3a52, Data2: 0x8c4e, Data3: 0x4b7a, Data4: [8]byte{0x9a, 0x51, 0x2e, 0x7c, 0x10, 0xd4, 0x83, 0x01}}
	sublayerID = wf.SublayerID{Data1: 0x6f1d3a52, Data2: 0x8c4e, Data3: 0x4b7a, Data4: [8]byte{0x9a, 0x51, 0x2e, 0x7c, 0x10, 0xd4, 0x83, 0x02}}
)

// Manager installs filters from Plan into this app's provider and sublayer.
type Manager struct {
	s *wf.Session
}

var _ windows.FilterManager = (*Manager)(nil)

// Open starts a WFP session. With dynamic, every object it adds disappears when the session
// closes or this process dies (spikes). The service opens a non-dynamic session: its filters
// outlive a crash so nothing leaks until recovery at the next start removes them (FR-018). They
// are not flagged persistent, so a reboot clears them too.
func Open(dynamic bool) (*Manager, error) {
	s, err := wf.New(&wf.Options{Name: "CustomVPNClient", Description: "Kill switch", Dynamic: dynamic})
	if err != nil {
		return nil, fmt.Errorf("wfp: open session: %w", err)
	}
	m := &Manager{s: s}
	if err := m.ensureObjects(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return m, nil
}

func (m *Manager) ensureObjects() error {
	ps, err := m.s.Providers()
	if err != nil {
		return err
	}
	if !hasProvider(ps) {
		if err := m.s.AddProvider(&wf.Provider{ID: providerID, Name: "CustomVPNClient"}); err != nil {
			return fmt.Errorf("wfp: add provider: %w", err)
		}
	}
	sls, err := m.s.Sublayers(providerID)
	if err != nil {
		return err
	}
	if len(sls) == 0 {
		err := m.s.AddSublayer(&wf.Sublayer{ID: sublayerID, Name: "CustomVPNClient kill switch", Provider: providerID, Weight: 0xffff})
		if err != nil {
			return fmt.Errorf("wfp: add sublayer: %w", err)
		}
	}
	return nil
}

func hasProvider(ps []*wf.Provider) bool {
	for _, p := range ps {
		if p.ID == providerID {
			return true
		}
	}
	return false
}

// Apply replaces this app's filters with fs. The new filters are added before the old ones are
// deleted, so there is never a moment without a kill switch; during the overlap both sets
// block everything not permitted (github.com/tailscale/wf exposes no transactions).
func (m *Manager) Apply(fs []windows.Filter) error {
	old, err := m.ours()
	if err != nil {
		return err
	}
	for _, f := range fs {
		conds, err := conditions(f)
		if err != nil {
			return fmt.Errorf("wfp: filter %q: %w", f.Name, err)
		}
		action := wf.ActionPermit
		if f.Action == windows.Block {
			action = wf.ActionBlock
		}
		layers := []wf.LayerID{wf.LayerALEAuthConnectV4, wf.LayerALEAuthRecvAcceptV4}
		if f.IPv6 {
			layers = []wf.LayerID{wf.LayerALEAuthConnectV6, wf.LayerALEAuthRecvAcceptV6}
		}
		for _, layer := range layers {
			guid, err := win.GenerateGUID()
			if err != nil {
				return err
			}
			r := &wf.Rule{ID: wf.RuleID(guid), Name: f.Name, Layer: layer, Sublayer: sublayerID,
				Provider: providerID, Weight: uint64(f.Weight), Conditions: conds, Action: action}
			if err := m.s.AddRule(r); err != nil {
				return fmt.Errorf("wfp: add rule %q: %w", f.Name, err)
			}
		}
	}
	return m.delete(old)
}

// ours returns the IDs of this app's rules.
func (m *Manager) ours() ([]wf.RuleID, error) {
	rs, err := m.s.Rules()
	if err != nil {
		return nil, err
	}
	var ids []wf.RuleID
	for _, r := range rs {
		if r.Provider == providerID {
			ids = append(ids, r.ID)
		}
	}
	return ids, nil
}

func (m *Manager) delete(ids []wf.RuleID) error {
	var errs []error
	for _, id := range ids {
		if err := m.s.DeleteRule(id); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func conditions(f windows.Filter) ([]*wf.Match, error) {
	var ms []*wf.Match
	if f.AppPath != "" {
		id, err := wf.AppID(f.AppPath)
		if err != nil {
			return nil, err
		}
		ms = append(ms, &wf.Match{Field: wf.FieldALEAppID, Op: wf.MatchTypeEqual, Value: id})
	}
	if f.Interface != "" {
		luid, err := windows.AliasToLUID(f.Interface)
		if err != nil {
			return nil, err
		}
		ms = append(ms, &wf.Match{Field: wf.FieldIPLocalInterface, Op: wf.MatchTypeEqual, Value: luid})
	}
	if f.Remote.IsValid() {
		ms = append(ms, &wf.Match{Field: wf.FieldIPRemoteAddress, Op: wf.MatchTypeEqual, Value: f.Remote})
	}
	if f.Loopback {
		ms = append(ms, &wf.Match{Field: wf.FieldFlags, Op: wf.MatchTypeFlagsAllSet, Value: wf.ConditionFlagIsLoopback})
	}
	if f.Protocol != 0 {
		ms = append(ms, &wf.Match{Field: wf.FieldIPProtocol, Op: wf.MatchTypeEqual, Value: wf.IPProto(f.Protocol)})
	}
	if f.LocalPort != 0 {
		ms = append(ms, &wf.Match{Field: wf.FieldIPLocalPort, Op: wf.MatchTypeEqual, Value: f.LocalPort})
	}
	if f.ICMPType != 0 { // FWPM_CONDITION_ICMP_TYPE is an alias of the local port field
		ms = append(ms, &wf.Match{Field: wf.FieldIPLocalPort, Op: wf.MatchTypeEqual, Value: uint16(f.ICMPType)})
	}
	if f.RemotePort != 0 {
		ms = append(ms, &wf.Match{Field: wf.FieldIPRemotePort, Op: wf.MatchTypeEqual, Value: f.RemotePort})
	}
	return ms, nil
}

// RemoveAll deletes every rule of this app's provider.
func (m *Manager) RemoveAll() error {
	ids, err := m.ours()
	if err != nil {
		return err
	}
	return m.delete(ids)
}

// Installed reports whether any rule of this app's provider exists.
func (m *Manager) Installed() (bool, error) {
	ids, err := m.ours()
	return len(ids) > 0, err
}

// Close ends the session (a dynamic session removes its objects).
func (m *Manager) Close() error { return m.s.Close() }
