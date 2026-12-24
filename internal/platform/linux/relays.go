package linux

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"strings"
)

// RelayAddresses is bounded, temporary bootstrap data. Only a reconnect may
// carry it. The service still selects hosts from a validated VPN profile and
// verifies exit routes and DNS before announcing the connection.
type RelayAddresses map[string][]netip.Addr

func (r *RelayAddresses) UnmarshalJSON(b []byte) error {
	var values map[string][]netip.Addr
	if len(b) > 12288 || json.Unmarshal(b, &values) != nil || len(values) > 16 {
		return errors.New("invalid relay list")
	}
	for name, addrs := range values {
		if len(name) == 0 || len(name) > 253 || name != strings.ToLower(name) || len(addrs) == 0 || len(addrs) > 8 {
			return errors.New("invalid relay")
		}
		for _, ip := range addrs {
			if !ip.IsGlobalUnicast() || ip.Zone() != "" || ip.Is4In6() {
				return errors.New("invalid relay address")
			}
		}
	}
	*r = values
	return nil
}

func (r RelayAddresses) Resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, e := netip.ParseAddr(host); e == nil {
		return []netip.Addr{ip.Unmap()}, nil
	}
	if ips := r[strings.ToLower(strings.TrimSuffix(host, "."))]; len(ips) > 0 {
		return ips, nil
	}
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}
