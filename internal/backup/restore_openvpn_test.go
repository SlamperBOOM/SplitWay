package backup

import (
	"encoding/json"
	"testing"

	"splitway/internal/profile"
)

func TestRestoreOpenVPNUsesCanonicalImport(t *testing.T) {
	_, payload := source(t)
	for i := range payload.Profiles {
		p := &payload.Profiles[i].Profile
		if p.Protocol != profile.OpenVPN {
			continue
		}
		var s profile.OpenVPNSettings
		if err := json.Unmarshal(p.Settings, &s); err != nil {
			t.Fatal(err)
		}
		want := s.Config
		s.Config += "route 192.0.2.0 255.255.255.0\n"
		p.Settings, _ = json.Marshal(s)
		dst := newRepos(t)
		if _, err := dst.Restore(payload, Replace); err != nil {
			t.Fatal(err)
		}
		var got profile.OpenVPNSettings
		if err := json.Unmarshal(byName(t, dst, p.Name).Settings, &got); err != nil || got.Config != want {
			t.Fatal("restore did not normalize OpenVPN")
		}
		s.Config += "script-security 2\n"
		p.Settings, _ = json.Marshal(s)
		if _, err := dst.Restore(payload, Merge); err == nil {
			t.Fatal("restore accepted a forbidden directive")
		}
		return
	}
	t.Fatal("missing OpenVPN fixture")
}
