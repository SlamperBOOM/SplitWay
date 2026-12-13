package profile

import (
	"bytes"
	"encoding/json"
)

// Validate re-checks a stored profile and its secrets, for profiles that do not come from
// Parse (a backup, 003 US9): a supported protocol, a valid name, settings readable for the
// protocol, a server, and the secrets the protocol cannot work without.
func Validate(p Profile, secrets map[string]string) error {
	return Normalize(&p, secrets)
}

// Normalize validates a profile from a backup and rebuilds derived OpenVPN
// metadata from the same configuration the engine will use.
func Normalize(p *Profile, secrets map[string]string) error {
	if err := ValidateName(p.Name); err != nil {
		return invalid("%s: %s", p.Name, err.Error())
	}
	var target any
	switch p.Protocol {
	case AmneziaWG:
		target = &AWGSettings{}
	case OpenVPN:
		target = &OpenVPNSettings{}
	case VLESS, VMess, Trojan, Shadowsocks, Hysteria2:
		target = &ProxySettings{}
	default:
		return invalid("%s: protocol %q is not supported", p.Name, p.Protocol)
	}
	dec := json.NewDecoder(bytes.NewReader(p.Settings))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		return invalid("%s: settings cannot be read: %v", p.Name, err)
	}
	if s, ok := target.(*OpenVPNSettings); ok {
		canonical, _, err := CanonicalOpenVPN(*s, secrets)
		if err != nil {
			return err
		}
		p.Settings, err = json.Marshal(canonical)
		if err != nil {
			return err
		}
	}
	if p.Host() == "" {
		return invalid("%s: no server address", p.Name)
	}
	if p.Protocol == AmneziaWG && !isWGKey(secrets[SecretPrivateKey]) {
		return invalid("%s: the private key is missing", p.Name)
	}
	if (p.Protocol == VLESS || p.Protocol == VMess) && !isUUID(secrets[SecretUUID]) {
		return invalid("%s: the user id is missing", p.Name)
	}
	if (p.Protocol == Trojan || p.Protocol == Shadowsocks || p.Protocol == Hysteria2) && secrets[SecretPassword] == "" {
		return invalid("%s: the password is missing", p.Name)
	}
	if p.Protocol == Hysteria2 {
		var s ProxySettings
		_ = json.Unmarshal(p.Settings, &s)
		if s.Obfs != "" && secrets[SecretObfsPassword] == "" {
			return invalid("%s: the obfuscation password is missing", p.Name)
		}
	}
	return nil
}

// ReplaceAll stores ps as the whole profile list (backup restore); the caller validated them
// and stored their secrets.
func (r *Repo) ReplaceAll(ps []Profile) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.Store.Save(profilesDoc, profilesVersion, ps)
}
