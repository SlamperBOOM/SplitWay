package awg

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"customvpnclient/internal/profile"
)

// keyOrder is the canonical order of AmneziaWG options in the written config.
var keyOrder = []string{"Jc", "Jmin", "Jmax", "S1", "S2", "S3", "S4", "H1", "H2", "H3", "H4",
	"I1", "I2", "I3", "I4", "I5", "RekeyAfterTime", "RekeyTimeout", "RejectAfterTime",
	"KeepaliveTimeout", "MaxHandshakeAttempts", "RandomTrailers", "DisableCookies"}

// BuildConf writes the amneziawg-windows tunnel config: `Table = off` so the engine never
// touches routes (contract rule 4, spike S-1), AllowedIPs covering everything the data plane
// sends to it, and no DNS (the platform layer owns DNS). The result minus `Table` is
// re-validated with the importer, so a tampered store cannot inject options.
func BuildConf(s profile.AWGSettings, secrets map[string]string) (string, error) {
	var b strings.Builder
	line := func(k, v string) { fmt.Fprintf(&b, "%s = %s\r\n", k, v) }

	b.WriteString("[Interface]\r\n")
	line("PrivateKey", secrets[profile.SecretPrivateKey])
	addrs := make([]string, len(s.Address))
	v6 := false
	for i, a := range s.Address {
		addrs[i] = a.String()
		v6 = v6 || a.Addr().Is6()
	}
	line("Address", strings.Join(addrs, ", "))
	if s.MTU > 0 {
		line("MTU", strconv.Itoa(s.MTU))
	}
	keys := make([]string, 0, len(s.Obfuscation))
	for k := range s.Obfuscation {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int {
		ia, ib := slices.Index(keyOrder, a), slices.Index(keyOrder, b)
		if ia < 0 || ib < 0 { // unknown keys last; the re-validation rejects them
			return strings.Compare(fmt.Sprint(ia < 0, a), fmt.Sprint(ib < 0, b))
		}
		return ia - ib
	})
	for _, k := range keys {
		line(k, s.Obfuscation[k])
	}
	if hpk := secrets[profile.SecretHeaderKey]; hpk != "" {
		line("HeaderProtectionKey", hpk)
	}

	b.WriteString("\r\n[Peer]\r\n")
	line("PublicKey", s.Peer.PublicKey)
	if psk := secrets[profile.SecretPresharedKey]; psk != "" {
		line("PresharedKey", psk)
	}
	allowed := "0.0.0.0/0"
	if v6 {
		allowed += ", ::/0"
	}
	line("AllowedIPs", allowed)
	line("Endpoint", net.JoinHostPort(s.Peer.Endpoint.Host, strconv.Itoa(int(s.Peer.Endpoint.Port))))
	if s.Peer.PersistentKeepalive != "" {
		line("PersistentKeepalive", s.Peer.PersistentKeepalive)
	}
	conf := b.String()

	if _, err := profile.Parse(conf, "stored.conf"); err != nil {
		return "", fmt.Errorf("amneziawg: stored profile failed validation: %w", err)
	}
	return strings.Replace(conf, "[Interface]\r\n", "[Interface]\r\nTable = off\r\n", 1), nil
}
