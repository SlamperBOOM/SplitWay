package session

import (
	"context"
	"maps"
	"net/netip"
	"slices"
	"sync"
	"time"

	"splitway/internal/engine"
	"splitway/internal/profile"
)

// Latency is one profile's result of profile.latency (FR-017): RTTMs is the real delay of one
// request through the profile (Via proxy or tunnel), or the median of 3 ICMP echo probes to its
// server (Via icmp); NoAnswer when nothing came back.
type Latency struct {
	RTTMs    int64  `json:"rttMs"`
	NoAnswer bool   `json:"noAnswer,omitempty"`
	Via      string `json:"via"`
}

// How a latency was measured.
const (
	ViaProxy  = "proxy"  // a request through the proxy outbound, from the physical network
	ViaTunnel = "tunnel" // a request through the connected tunnel
	ViaICMP   = "icmp"   // ICMP echo to the server: AmneziaWG and OpenVPN profiles not connected
)

// URLTester measures real delay through sing-box (singbox.Tester.Delays in production); a
// target that did not answer is missing from the result.
type URLTester func(ctx context.Context, targets map[string]engine.LatencyTarget) (map[string]time.Duration, error)

// FailoverEvent is the session.failover event (FR-018).
type FailoverEvent struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Pinger sends one ICMP echo request (windows.Ping in production).
type Pinger func(ctx context.Context, addr netip.Addr, timeout time.Duration) (time.Duration, error)

// Resolver resolves a server name to its addresses.
type Resolver func(ctx context.Context, host string) ([]netip.Addr, error)

const (
	latencyProbes  = 3
	latencyTimeout = time.Second     // per probe
	latencyCap     = 5 * time.Second // whole check, all profiles (US8 scenario 1)
)

// Latency measures every profile (profile.latency). Proxy profiles and the connected profile
// get a real request through them; the rest get ICMP echo, since an AmneziaWG or OpenVPN
// server can only be tried for real by connecting to it.
func (m *Manager) Latency(ctx context.Context) (map[string]Latency, error) {
	if m.d.AllProfiles == nil || m.d.Ping == nil || m.d.ResolveServer == nil {
		return map[string]Latency{}, nil
	}
	ps, err := m.d.AllProfiles()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, latencyCap)
	defer cancel()
	out := map[string]Latency{}
	targets, via, icmp := m.latencyTargets(ctx, ps, out)
	var delays map[string]time.Duration
	var wg sync.WaitGroup
	if len(targets) > 0 {
		wg.Go(func() {
			var err error
			if delays, err = m.d.URLTest(ctx, targets); err != nil {
				m.d.Log.Warn("latency check through sing-box failed", "err", err)
			}
		})
	}
	ping := measureLatency(ctx, icmp, m.d.ResolveServer, m.d.Ping)
	wg.Wait()
	maps.Copy(out, ping)
	for id := range targets {
		if d, ok := delays[id]; ok {
			out[id] = Latency{RTTMs: max(d.Milliseconds(), 1), Via: via[id]}
		} else {
			out[id] = Latency{NoAnswer: true, Via: via[id]}
		}
	}
	return out, nil
}

// latencyTargets sorts the profiles: real-delay targets (the connected tunnel, proxy
// outbounds) and the profiles left to ICMP. A proxy profile whose outbound cannot be built
// goes straight to out as no answer.
func (m *Manager) latencyTargets(ctx context.Context, ps []profile.Profile, out map[string]Latency) (map[string]engine.LatencyTarget, map[string]string, []profile.Profile) {
	targets, via := map[string]engine.LatencyTarget{}, map[string]string{}
	if m.d.URLTest == nil || m.d.Engine == nil {
		return targets, via, ps
	}
	connected, iface := "", ""
	m.mu.Lock()
	if m.st.State == Connected {
		connected, iface = m.st.ProfileID, m.exitIface
	}
	m.mu.Unlock()
	var icmp []profile.Profile
	for _, p := range ps {
		if p.ID == connected && iface != "" {
			targets[p.ID], via[p.ID] = engine.LatencyTarget{Interface: iface}, ViaTunnel
			continue
		}
		eng, err := m.d.Engine(p)
		o, ok := eng.Adapter.(engine.Outbounder)
		if err != nil || !ok {
			icmp = append(icmp, p)
			continue
		}
		var secrets map[string]string
		if p.SecretRef != "" && m.d.Secrets != nil {
			secrets, _ = m.d.Secrets(p.SecretRef)
		}
		ob, err := o.Outbound(ctx, p, secrets)
		if err != nil {
			out[p.ID] = Latency{NoAnswer: true, Via: ViaProxy}
			continue
		}
		targets[p.ID], via[p.ID] = engine.LatencyTarget{Outbound: ob}, ViaProxy
	}
	return targets, via, icmp
}

// serverAddr is the address probes go to: the profile's server, the first address a name
// resolves to.
func serverAddr(ctx context.Context, p profile.Profile, resolve Resolver) (netip.Addr, bool) {
	host := p.Host()
	if host == "" {
		return netip.Addr{}, false
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return a.Unmap(), true
	}
	ips, err := resolve(ctx, host)
	if err != nil || len(ips) == 0 {
		return netip.Addr{}, false
	}
	return ips[0].Unmap(), true
}

func measureLatency(ctx context.Context, ps []profile.Profile, resolve Resolver, ping Pinger) map[string]Latency {
	out := make(map[string]Latency, len(ps))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, p := range ps {
		wg.Go(func() {
			l := Latency{NoAnswer: true, Via: ViaICMP}
			if a, ok := serverAddr(ctx, p, resolve); ok {
				var rtts []time.Duration
				for range latencyProbes {
					if ctx.Err() != nil {
						break
					}
					if d, err := ping(ctx, a, latencyTimeout); err == nil {
						rtts = append(rtts, d)
					}
				}
				if len(rtts) > 0 {
					slices.Sort(rtts)
					l = Latency{RTTMs: rtts[len(rtts)/2].Milliseconds(), Via: ViaICMP}
				}
			}
			mu.Lock()
			out[p.ID] = l
			mu.Unlock()
		})
	}
	wg.Wait()
	return out
}

// probeAddrs lists the profiles' server addresses, without duplicates, for the kill-switch
// permit that lets latency probes out while connected (FR-017). Names that do not resolve
// are skipped.
func probeAddrs(ctx context.Context, ps []profile.Profile, resolve Resolver) []netip.Addr {
	var out []netip.Addr
	for _, p := range ps {
		if a, ok := serverAddr(ctx, p, resolve); ok && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// probeTargets returns probeAddrs of every stored profile, bounded in time so a slow resolver
// cannot hold up connect.
func (m *Manager) probeTargets(ctx context.Context, backupID string) []netip.Addr {
	if m.d.AllProfiles == nil || m.d.ResolveServer == nil || m.d.Ping == nil {
		return nil
	}
	ps, err := m.d.AllProfiles()
	if err != nil {
		m.d.Log.Warn("latency probe targets unavailable", "err", err)
		return nil
	}
	// The service caches these lookups for reconnects, when the kill
	// switch blocks system DNS. Give the backup first use of the budget.
	if backupID != "" {
		if i := slices.IndexFunc(ps, func(p profile.Profile) bool { return p.ID == backupID }); i > 0 {
			ps = slices.Clone(ps)
			ps[0], ps[i] = ps[i], ps[0]
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return probeAddrs(ctx, ps, m.d.ResolveServer)
}
