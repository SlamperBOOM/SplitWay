package singbox

import (
	"bytes"
	"encoding/json"
	"flag"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go4.org/netipx"

	"splitway/internal/engine"
	"splitway/internal/policy"
	"splitway/internal/profile"
	"splitway/internal/rules"
)

var update = flag.Bool("update", false, "rewrite golden files")

const goldenDir = "../../../tests/testdata/golden/singbox"

// pinnedBinary is the sing-box fetched by tools/fetchengines; tests use it for `sing-box check`
// when present.
const pinnedBinary = "../../../engines/bin/sing-box/splitway-core.exe"

func addrs(s ...string) []netip.Addr {
	out := make([]netip.Addr, len(s))
	for i, a := range s {
		out[i] = netip.MustParseAddr(a)
	}
	return out
}

var awgExit = engine.Exit{Interface: "cvpn-awg", DNS: addrs("1.1.1.1", "1.0.0.1"), ServerIPs: addrs("198.51.100.77")}

// proxyExit is a VLESS Reality outbound exit (003 US10).
var proxyExit = func() engine.Exit {
	ob, err := proxyOutbound(profile.VLESS, profile.ProxySettings{Server: "proxy.example.com", Port: 443, Security: "reality",
		SNI: "www.example.com", Fingerprint: "chrome", RealityPublicKey: "BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc",
		RealityShortID: "6ba85179e30d4fc2", Flow: "xtls-rprx-vision"},
		engine.Secrets{profile.SecretUUID: "3f1c2a8e-1111-2222-3333-444455556666"}, netip.MustParseAddr("203.0.113.10"))
	if err != nil {
		panic(err)
	}
	return engine.Exit{Outbound: ob, DNS: []netip.Addr{ProxyDNS}, ServerIPs: addrs("203.0.113.10")}
}()

var cases = map[string]Input{
	"proxy-blacklist": {Exit: proxyExit, LocalDNS: addrs("192.168.1.1"), RuleDir: goldenRuleDir,
		Plan: policy.Plan{Mode: rules.Blacklist, Domains: []string{"bank.example"}, Suffixes: []string{".example.org"}}},
	"awg-off-local": {Exit: awgExit},
	// Amnezia servers hand out a resolver and a tunnel address inside a private range; both stay
	// in the tunnel (004 FR-007).
	"awg-off-private-dns": {Exit: engine.Exit{Interface: "cvpn-awg", DNS: addrs("172.29.172.254"), ServerIPs: addrs("198.51.100.77"),
		Subnets: []netip.Prefix{netip.MustParsePrefix("172.29.172.0/24")}}},
	"ovpn-off-ipv6": {Exit: engine.Exit{Interface: "OpenVPN Data Channel Offload", DNS: addrs("10.8.0.1"),
		ServerIPs: addrs("203.0.113.5", "2001:db8::5"), HasIPv6: true, Subnets: []netip.Prefix{netip.MustParsePrefix("10.8.0.0/24")}}},
	// A whitelist naming private ranges pulls them into the tunnel (004 FR-008).
	"awg-whitelist-private": {Exit: awgExit, LocalDNS: addrs("192.168.1.1"), RuleDir: goldenRuleDir,
		Plan: policy.Plan{Mode: rules.Whitelist, RuleCount: 2, Prefixes: []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16"), netip.MustParsePrefix("192.168.5.7/32")}}},
}

// cfg is the subset of the sing-box config the assertions read.
type cfg struct {
	DNS struct {
		Servers []struct {
			Type, Tag, Server, Detour string
		} `json:"servers"`
		Final string `json:"final"`
	} `json:"dns"`
	Inbounds []struct {
		Type                string   `json:"type"`
		InterfaceName       string   `json:"interface_name"`
		Address             []string `json:"address"`
		AutoRoute           bool     `json:"auto_route"`
		StrictRoute         bool     `json:"strict_route"`
		RouteExcludeAddress []string `json:"route_exclude_address"`
	} `json:"inbounds"`
	Outbounds []struct {
		Type, Tag     string
		BindInterface string `json:"bind_interface"`
	} `json:"outbounds"`
	Route struct {
		Final               string           `json:"final"`
		AutoDetectInterface bool             `json:"auto_detect_interface"`
		Rules               []map[string]any `json:"rules"`
	} `json:"route"`
}

func compile(t *testing.T, in Input) (cfg, []byte) {
	t.Helper()
	b, err := Compile(in)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	var c cfg
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
	return c, b
}

func TestCompileGolden(t *testing.T) {
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			_, got := compile(t, in)
			// Canonicalize only the test work-directory prefix. Other paths,
			// application matchers and all network settings stay byte-exact.
			if filepath.Separator == '/' {
				got = bytes.ReplaceAll(got, []byte(`"path": "/run/splitway/`), []byte(`"path": "C:\\ProgramData\\Splitway\\run\\`))
			}
			path := filepath.Join(goldenDir, name+".json")
			if *update {
				_ = os.MkdirAll(goldenDir, 0o750)
				if err := os.WriteFile(path, got, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("golden missing (go test -update): %v", err)
			}
			if !bytes.Equal(bytes.TrimSpace(want), bytes.TrimSpace(got)) {
				t.Errorf("golden mismatch for %s\n got: %s", name, got)
			}
		})
	}
}

func TestCompileStructure(t *testing.T) {
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			c, _ := compile(t, in)
			if len(c.Inbounds) != 1 || c.Inbounds[0].Type != "tun" || !c.Inbounds[0].AutoRoute || !c.Inbounds[0].StrictRoute {
				t.Fatalf("want one strict auto-route TUN inbound: %+v", c.Inbounds)
			}
			tun := c.Inbounds[0]
			if tun.InterfaceName != TunName {
				t.Errorf("TUN name %q, want %q", tun.InterfaceName, TunName)
			}
			// IPv6 always enters the TUN, so it can be rejected instead of leaking (FR-015).
			if len(tun.Address) != 2 {
				t.Errorf("TUN needs an IPv4 and an IPv6 address: %v", tun.Address)
			}
			tunNet := netip.MustParsePrefix(tun.Address[0])
			for _, p := range policy.LocalRanges {
				if p.Overlaps(tunNet) {
					t.Errorf("TUN subnet %s overlaps excluded local range %s", tunNet, p)
				}
			}
			if tunNet.Masked() != TunPrefix {
				t.Errorf("TunPrefix %s differs from the TUN subnet %s", TunPrefix, tunNet)
			}
			for _, ip := range in.Exit.ServerIPs {
				if !slices.Contains(tun.RouteExcludeAddress, netip.PrefixFrom(ip, ip.BitLen()).String()) {
					t.Errorf("server %s not excluded from the TUN", ip)
				}
			}
			// 004 FR-006: the local network always bypasses; FR-007: the tunnel's subnets never.
			ex := excluded(t, tun.RouteExcludeAddress)
			for _, a := range []string{"fe80::1", "169.254.1.1", "224.0.0.251"} {
				if !ex.Contains(netip.MustParseAddr(a)) {
					t.Errorf("local address %s not excluded from the TUN", a)
				}
			}
			for _, s := range in.Exit.Subnets {
				if ex.OverlapsPrefix(s) {
					t.Errorf("tunnel subnet %s excluded from the TUN", s)
				}
			}
			// The exit resolver must never be excluded, even inside a private range (lab 2026-11-27).
			for _, r := range tun.RouteExcludeAddress {
				if netip.MustParsePrefix(r).Contains(in.Exit.DNS[0]) {
					t.Errorf("exit resolver %s excluded from the TUN by %s", in.Exit.DNS[0], r)
				}
			}
			var vpn bool
			for _, o := range c.Outbounds {
				proxy := len(in.Exit.Outbound) > 0 && o.Type != "direct"
				if o.Tag == "vpn" && (proxy || o.Type == "direct" && o.BindInterface == in.Exit.Interface) {
					vpn = true
				}
			}
			wantFinal := "vpn"
			if in.Plan.Mode == rules.Whitelist {
				wantFinal = "bypass"
			}
			if !vpn || c.Route.Final != wantFinal || !c.Route.AutoDetectInterface {
				t.Errorf("unlisted traffic must go to %s, tunneled traffic to the exit via bind_interface: final=%q outbounds=%+v", wantFinal, c.Route.Final, c.Outbounds)
			}
			var hijack, reject6 bool
			for _, r := range c.Route.Rules {
				if r["action"] == "hijack-dns" {
					hijack = true
				}
				if r["action"] == "reject" && r["ip_version"] == float64(6) && r["rule_set"] == nil {
					reject6 = true
				}
			}
			if !hijack {
				t.Error("DNS is not hijacked into sing-box (FR-014)")
			}
			if reject6 == in.Exit.HasIPv6 {
				t.Errorf("IPv6 reject rule = %v with HasIPv6 = %v", reject6, in.Exit.HasIPv6)
			}
			if in.Plan.Mode == rules.Whitelist && len(in.LocalDNS) > 0 {
				return // unlisted names use the local resolver (TestWhitelistDNS)
			}
			final := false
			for _, s := range c.DNS.Servers {
				final = final || (s.Tag == c.DNS.Final && s.Server == in.Exit.DNS[0].String() && s.Detour == "vpn")
				if s.Tag == "vpn-dns" && len(in.Exit.Outbound) > 0 && s.Type != "tcp" {
					t.Errorf("exit resolver through a proxy outbound over %s, want tcp", s.Type)
				}
			}
			if !final {
				t.Errorf("final DNS server is not the exit resolver %s through the tunnel: %+v", in.Exit.DNS[0], c.DNS)
			}
		})
	}
}

func TestCompileRejects(t *testing.T) {
	for name, in := range map[string]Input{
		"outbound without tag":   {Exit: engine.Exit{Outbound: json.RawMessage(`{"type":"vless"}`), DNS: awgExit.DNS, ServerIPs: awgExit.ServerIPs}},
		"outbound not object":    {Exit: engine.Exit{Outbound: json.RawMessage(`[]`), DNS: awgExit.DNS, ServerIPs: awgExit.ServerIPs}},
		"outbound and interface": {Exit: engine.Exit{Outbound: json.RawMessage(`{"tag":"vpn"}`), Interface: "x", DNS: awgExit.DNS, ServerIPs: awgExit.ServerIPs}},
		"no interface":           {Exit: engine.Exit{DNS: awgExit.DNS, ServerIPs: awgExit.ServerIPs}},
		"no dns":                 {Exit: engine.Exit{Interface: "x", ServerIPs: awgExit.ServerIPs}},
		"no server ips":          {Exit: engine.Exit{Interface: "x", DNS: awgExit.DNS}},
		"quote in alias":         {Exit: engine.Exit{Interface: `a"b`, DNS: awgExit.DNS, ServerIPs: awgExit.ServerIPs}},
	} {
		if _, err := Compile(in); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// TestCompileAcceptedBySingBox runs the pinned binary's config check, so the golden files are
// known to be valid for the exact sing-box version we ship.
func TestCompileAcceptedBySingBox(t *testing.T) {
	if _, err := os.Stat(pinnedBinary); err != nil {
		t.Skip("pinned sing-box not fetched (go run ./tools/fetchengines)")
	}
	for name, in := range cases {
		in.ProxyStats = true
		in.RuleDir = t.TempDir() // the rule-set files must exist for the check
		if err := WriteRuleSets(in.RuleDir, in.Plan); err != nil {
			t.Fatal(err)
		}
		_, b := compile(t, in)
		p := filepath.Join(t.TempDir(), name+".json")
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(pinnedBinary, "check", "-c", p).CombinedOutput()
		if err != nil || strings.Contains(string(out), "WARN") {
			t.Errorf("%s: sing-box check: %v\n%s", name, err, out)
		}
	}
}

func excluded(t *testing.T, routes []string) *netipx.IPSet {
	t.Helper()
	var b netipx.IPSetBuilder
	for _, r := range routes {
		b.AddPrefix(netip.MustParsePrefix(r))
	}
	s, err := b.IPSet()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// 004 FR-006..FR-008: which private addresses bypass the TUN in each mode.
func TestLocalBypassCutOuts(t *testing.T) {
	x := engine.Exit{Interface: "cvpn-awg", DNS: addrs("10.8.0.1", "172.29.172.254"), ServerIPs: addrs("198.51.100.77"),
		Subnets: []netip.Prefix{netip.MustParsePrefix("10.8.0.0/24")}}
	named := []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16"), netip.MustParsePrefix("192.168.5.7/32")}
	for _, mode := range []rules.Mode{rules.Off, rules.Blacklist, rules.Whitelist} {
		t.Run(string(mode), func(t *testing.T) {
			plan := policy.Plan{Mode: mode}
			if mode != rules.Off {
				plan.Prefixes = named
			}
			c, _ := compile(t, Input{Exit: x, Plan: plan, RuleDir: goldenRuleDir})
			ex := excluded(t, c.Inbounds[0].RouteExcludeAddress)
			for _, a := range []string{"192.168.1.10", "10.9.0.1", "fe80::1", "fd00::1", "255.255.255.255"} {
				if !ex.Contains(netip.MustParseAddr(a)) {
					t.Errorf("local %s goes through the TUN", a)
				}
			}
			for _, a := range []string{"10.8.0.1", "10.8.0.77", "172.29.172.254"} {
				if ex.Contains(netip.MustParseAddr(a)) {
					t.Errorf("exit DNS or tunnel subnet %s bypasses the TUN", a)
				}
			}
			for _, a := range []string{"10.20.3.4", "192.168.5.7"} {
				if got, want := ex.Contains(netip.MustParseAddr(a)), mode != rules.Whitelist; got != want {
					t.Errorf("listed private %s excluded = %v, want %v", a, got, want)
				}
			}
		})
	}
}
