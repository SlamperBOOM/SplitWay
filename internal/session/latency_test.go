package session

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"customvpnclient/internal/engine"
	"customvpnclient/internal/engine/singbox"
	"customvpnclient/internal/profile"
)

func awgProfile(id, host string) profile.Profile {
	s, _ := json.Marshal(profile.AWGSettings{Peer: profile.AWGPeer{Endpoint: profile.Endpoint{Host: host, Port: 51820}}})
	return profile.Profile{ID: id, Protocol: profile.AmneziaWG, Settings: s}
}

func ovpnProfile(id string, hosts ...string) profile.Profile {
	var rs []profile.Remote
	for _, h := range hosts {
		rs = append(rs, profile.Remote{Host: h, Port: 1194})
	}
	s, _ := json.Marshal(profile.OpenVPNSettings{Remotes: rs})
	return profile.Profile{ID: id, Protocol: profile.OpenVPN, Settings: s}
}

// fakePinger answers per address from a script of round-trip times; a negative value is a loss.
type fakePinger struct {
	mu     sync.Mutex
	script map[netip.Addr][]time.Duration
	sent   map[netip.Addr]int
	delay  time.Duration
}

func (f *fakePinger) ping(ctx context.Context, a netip.Addr, _ time.Duration) (time.Duration, error) {
	f.mu.Lock()
	n := f.sent[a]
	f.sent[a]++
	rtts := f.script[a]
	f.mu.Unlock()
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	if n >= len(rtts) || rtts[n] < 0 {
		return 0, errors.New("timeout")
	}
	return rtts[n], nil
}

func resolveFake(_ context.Context, host string) ([]netip.Addr, error) {
	if host == "vpn.example.com" {
		return []netip.Addr{netip.MustParseAddr("198.51.100.20"), netip.MustParseAddr("198.51.100.21")}, nil
	}
	return nil, errors.New("no such host")
}

func TestMeasureLatency(t *testing.T) {
	a, b, c := netip.MustParseAddr("203.0.113.1"), netip.MustParseAddr("198.51.100.20"), netip.MustParseAddr("203.0.113.3")
	p := &fakePinger{sent: map[netip.Addr]int{}, script: map[netip.Addr][]time.Duration{
		a: {30 * time.Millisecond, 10 * time.Millisecond, 20 * time.Millisecond},
		b: {50 * time.Millisecond, -1, 70 * time.Millisecond},
		c: {-1, -1, -1},
	}}
	ps := []profile.Profile{
		awgProfile("awg", "203.0.113.1"),
		ovpnProfile("ovpn", "vpn.example.com", "203.0.113.9"),
		awgProfile("lost", "203.0.113.3"),
		awgProfile("unresolved", "nowhere.invalid"),
		{ID: "noserver", Protocol: profile.OpenVPN, Settings: json.RawMessage(`{}`)},
	}
	got := measureLatency(context.Background(), ps, resolveFake, p.ping)
	want := map[string]Latency{
		"awg":        {RTTMs: 20, Via: ViaICMP},
		"ovpn":       {RTTMs: 70, Via: ViaICMP}, // answers 50 and 70: the upper middle
		"lost":       {NoAnswer: true, Via: ViaICMP},
		"unresolved": {NoAnswer: true, Via: ViaICMP},
		"noserver":   {NoAnswer: true, Via: ViaICMP},
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: %+v, want %+v", id, got[id], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("results %v", got)
	}
	if p.sent[netip.MustParseAddr("198.51.100.21")] != 0 || p.sent[netip.MustParseAddr("203.0.113.9")] != 0 {
		t.Error("probed an address other than the first one of the first remote")
	}
	if p.sent[a] != 3 {
		t.Errorf("probes to %s: %d, want 3", a, p.sent[a])
	}
}

// Profiles are measured in parallel, and the whole check ends within the 5 s cap even when
// every probe hangs.
func TestMeasureLatencyParallelAndCapped(t *testing.T) {
	var ps []profile.Profile
	for i := range 10 {
		ps = append(ps, awgProfile(string(rune('a'+i)), netip.AddrFrom4([4]byte{203, 0, 113, byte(i + 1)}).String()))
	}
	slow := &fakePinger{sent: map[netip.Addr]int{}, delay: 300 * time.Millisecond, script: map[netip.Addr][]time.Duration{}}
	for _, p := range ps {
		slow.script[netip.MustParseAddr(p.Host())] = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	}
	start := time.Now()
	got := measureLatency(context.Background(), ps, resolveFake, slow.ping)
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("10 profiles x 3 probes of 300 ms took %v: not parallel", d)
	}
	if got["a"].RTTMs != 1 {
		t.Fatalf("result %+v", got["a"])
	}

	hang := &fakePinger{sent: map[netip.Addr]int{}, delay: time.Hour}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond) // stands in for the 5 s cap
	defer cancel()
	start = time.Now()
	got = measureLatency(ctx, ps[:2], resolveFake, hang.ping)
	if time.Since(start) > time.Second || !got["a"].NoAnswer {
		t.Fatalf("hanging probes not cut off: %v, %+v", time.Since(start), got)
	}
}

func TestProbeAddrs(t *testing.T) {
	ps := []profile.Profile{awgProfile("a", "203.0.113.1"), ovpnProfile("b", "vpn.example.com"), awgProfile("c", "203.0.113.1"), awgProfile("d", "nowhere.invalid")}
	got := probeAddrs(context.Background(), ps, resolveFake)
	want := []netip.Addr{netip.MustParseAddr("203.0.113.1"), netip.MustParseAddr("198.51.100.20")}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("probe addresses %v, want %v (unique, first address, unresolved skipped)", got, want)
	}
}

// outAdapter is a proxy engine: its outbound carries the secret it was given.
type outAdapter struct {
	engine.Adapter
	err error
}

func (o outAdapter) Outbound(_ context.Context, p profile.Profile, secrets engine.Secrets) (json.RawMessage, error) {
	return json.RawMessage(`{"type":"vless","server":"` + p.ID + `","uuid":"` + secrets[profile.SecretUUID] + `"}`), o.err
}

// Proxy profiles and the connected tunnel get a real request through sing-box; the other
// profiles get ICMP (FR-017).
func TestLatencyRealDelay(t *testing.T) {
	ps := []profile.Profile{
		{ID: "vless", Protocol: profile.VLESS, SecretRef: "ref"},
		{ID: "broken", Protocol: profile.Trojan},
		{ID: "dead", Protocol: profile.VLESS},
		awgProfile("awg-on", "203.0.113.1"),
		awgProfile("awg-off", "203.0.113.2"),
	}
	var got map[string]singbox.Target
	m := NewManager(Deps{
		AllProfiles:   func() ([]profile.Profile, error) { return ps, nil },
		ResolveServer: resolveFake,
		Ping: (&fakePinger{sent: map[netip.Addr]int{}, script: map[netip.Addr][]time.Duration{
			netip.MustParseAddr("203.0.113.2"): {9 * time.Millisecond, 9 * time.Millisecond, 9 * time.Millisecond},
		}}).ping,
		Secrets: func(string) (map[string]string, error) {
			return map[string]string{profile.SecretUUID: "fake-uuid"}, nil
		},
		Engine: func(p profile.Profile) (Engine, error) {
			switch p.ID {
			case "vless", "dead":
				return Engine{Adapter: outAdapter{}}, nil
			case "broken":
				return Engine{Adapter: outAdapter{err: errors.New("no password")}}, nil
			}
			return Engine{}, nil // AmneziaWG: no outbound
		},
		URLTest: func(_ context.Context, ts map[string]singbox.Target) (map[string]time.Duration, error) {
			got = ts
			return map[string]time.Duration{"vless": 240 * time.Millisecond, "awg-on": 85 * time.Millisecond}, nil
		},
	})
	m.st = Status{State: Connected, ProfileID: "awg-on"}
	m.exitIface = "CustomVPNClient-AmneziaWG"
	res, err := m.Latency(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Latency{
		"vless":   {RTTMs: 240, Via: ViaProxy},
		"broken":  {NoAnswer: true, Via: ViaProxy},
		"dead":    {NoAnswer: true, Via: ViaProxy},
		"awg-on":  {RTTMs: 85, Via: ViaTunnel},
		"awg-off": {RTTMs: 9, Via: ViaICMP},
	}
	for id, w := range want {
		if res[id] != w {
			t.Errorf("%s: %+v, want %+v", id, res[id], w)
		}
	}
	if len(got) != 3 || got["awg-on"].Interface != "CustomVPNClient-AmneziaWG" || !strings.Contains(string(got["vless"].Outbound), "fake-uuid") {
		t.Errorf("targets %+v", got)
	}

	// Disconnected, the AmneziaWG profile is pinged like the others.
	m.st = Status{State: Disconnected, ProfileID: "awg-on"}
	got = nil
	res, _ = m.Latency(context.Background())
	if _, ok := got["awg-on"]; ok || res["awg-on"].Via != ViaICMP {
		t.Errorf("disconnected: targets %v, awg-on %+v", got, res["awg-on"])
	}
}
