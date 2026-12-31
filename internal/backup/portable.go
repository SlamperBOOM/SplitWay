package backup

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"splitway/internal/profile"
	"time"
)

func (p Payload) Fingerprint() (string, error) {
	p.Lists = slices.Clone(p.Lists)
	for i := range p.Lists {
		p.Lists[i].Version = ""
	}
	p.Profiles = slices.Clone(p.Profiles)
	for i := range p.Profiles {
		p.Profiles[i].Profile.UpdatedAt = time.Time{}
	}
	p.CreatedAt = time.Time{}
	p.ClientVersion = ""
	data, err := json.Marshal(p)
	defer clear(data)
	return fmt.Sprintf("%x", sha256.Sum256(data)), err
}
func (p Payload) Check() error {
	ps := make([]profile.Profile, len(p.Profiles))
	for i, e := range p.Profiles {
		ps[i] = e.Profile
		if err := profile.Normalize(&ps[i], e.Secrets); err != nil {
			return err
		}
		if profile.Extension(ps[i].Protocol) != "" {
			if _, err := profile.Portable(ps[i], e.Secrets); err != nil {
				return err
			}
		}
	}
	for _, v := range p.Policies {
		if err := v.Validate(); err != nil {
			return err
		}
	}
	for _, v := range p.Lists {
		if err := v.Validate(); err != nil {
			return err
		}
	}
	if err := p.Settings.Validate(); err != nil {
		return err
	}
	return validateLinks(ps, p.Policies, p.Lists)
}
