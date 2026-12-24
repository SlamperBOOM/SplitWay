//go:build (linux && !android) || darwin

package main

import (
	"context"
	"encoding/json"
	"net/netip"
	"slices"
	"strings"
	"time"

	"splitway/internal/platform/linux"
	"splitway/internal/profile"
)

// The system resolver is itself protected when a connection drops. Collect
// only the current and fallback VPN server addresses before the initial lock.
// Keep them in memory for this user-initiated session, across daemon restarts.
func (v *VPN) bootstrap(ctx context.Context, id string, connected bool) (linux.RelayAddresses, bool) {
	var names []string
	required := 0
	targetRead := false
	add := func(host string) {
		host = strings.ToLower(strings.TrimSuffix(host, "."))
		if _, e := netip.ParseAddr(host); e == nil || len(host) == 0 || len(host) > 253 || len(names) >= 16 || slices.Contains(names, host) {
			return
		}
		names = append(names, host)
	}
	v.dataMu.Lock()
	for i := 0; i < 2 && id != ""; i++ {
		p, e := v.lib.profiles.Get(id)
		if e != nil {
			break
		}
		if p.Protocol == profile.OpenVPN {
			var cfg profile.OpenVPNSettings
			if json.Unmarshal(p.Settings, &cfg) == nil {
				for _, remote := range cfg.Remotes {
					add(remote.Host)
				}
			}
		} else {
			add(p.Host())
		}
		if i == 0 {
			targetRead = true
			required = len(names)
		}
		id = p.FailoverProfileID
	}
	v.dataMu.Unlock()
	if len(names) == 0 {
		// A numeric address needs no DNS. A locked or missing target is
		// different: keep the current tunnel until we can read the profile.
		return nil, targetRead
	}
	// A protected switch must finish resolving the target on the existing
	// tunnel. The host resolver may already be changing DNS routes. Do not
	// close the current session on a timeout or retry through a physical DNS.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	type lookup struct {
		host      string
		addresses []netip.Addr
	}
	results := make(chan lookup, len(names))
	for _, host := range names {
		go func() {
			var ips []netip.Addr
			if connected {
				if v.lookupConnected != nil {
					ips, _ = v.lookupConnected(ctx, host)
				}
			} else if v.relayLookup != nil {
				ips, _ = v.relayLookup(ctx, "ip", host)
			}
			results <- lookup{host, ips}
		}()
	}
	out := linux.RelayAddresses{}
collect:
	for range names {
		select {
		case <-ctx.Done():
			break collect
		case res := <-results:
			for _, ip := range res.addresses {
				ip = ip.Unmap()
				if ip.IsGlobalUnicast() && ip.Zone() == "" && len(out[res.host]) < 8 {
					out[res.host] = append(out[res.host], ip)
				}
			}
		}
	}
	for _, host := range names[:required] {
		if len(out[host]) == 0 {
			return out, false
		}
	}
	return out, true
}
