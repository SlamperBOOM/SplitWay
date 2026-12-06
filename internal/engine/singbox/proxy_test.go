package singbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"customvpnclient/internal/engine"
	"customvpnclient/internal/policy"
	"customvpnclient/internal/profile"
)

const sharelinkDir = "../../../tests/testdata/sharelinks/valid"

// proxyProfile parses a share-link sample into a stored profile and its secrets.
func proxyProfile(t *testing.T, file string) (profile.Profile, engine.Secrets) {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	p, err := profile.Parse(string(b), "")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	s, _ := json.Marshal(p.Settings)
	return profile.Profile{Name: p.Name, Protocol: p.Protocol, Settings: s}, p.Secrets
}

var resolved = []netip.Addr{netip.MustParseAddr("2001:db8::9"), netip.MustParseAddr("198.51.100.9")}

func fakeResolve(_ context.Context, host string) ([]netip.Addr, error) {
	if host == "unknown.example" {
		return nil, errors.New("no such host")
	}
	return resolved, nil
}

// TestProxyExitGolden: every share-link sample gives an outbound exit with the expected fields
// (golden/singbox/proxy-<sample>.json), and the pinned sing-box accepts the full config.
func TestProxyExitGolden(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(sharelinkDir, "*.txt"))
	if len(files) < 8 {
		t.Fatalf("found %d share-link samples", len(files))
	}
	_, binErr := os.Stat(pinnedBinary)
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".txt")
		t.Run(name, func(t *testing.T) {
			p, secrets := proxyProfile(t, f)
			a := NewProxy(fakeResolve)
			if _, err := a.Start(context.Background()); err == nil {
				t.Error("Start before Prepare succeeded")
			}
			if _, err := a.Prepare(context.Background(), p, secrets); err != nil {
				t.Fatalf("Prepare: %v", err)
			}
			x, err := a.Start(context.Background())
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			if x.Interface != "" || len(x.DNS) != 1 || x.DNS[0] != ProxyDNS || x.HasIPv6 {
				t.Errorf("exit %+v: want no interface, DNS 1.1.1.1, IPv4 only", x)
			}
			var o struct {
				Type, Tag, Server, UUID, Password string
			}
			if err := json.Unmarshal(x.Outbound, &o); err != nil || o.Tag != "vpn" || o.Type == "" {
				t.Fatalf("outbound %s %v", x.Outbound, err)
			}
			if o.Type != string(p.Protocol) { // the protocol names are sing-box's outbound types
				t.Errorf("outbound type %q for %s", o.Type, p.Protocol)
			}
			if o.UUID+o.Password != secrets[profile.SecretUUID]+secrets[profile.SecretPassword] {
				t.Error("outbound does not carry the profile's secret")
			}
			// A name resolves to the fake addresses: dial IPv4, bypass all; an IP is used as is.
			host := p.Host()
			if ip, err := netip.ParseAddr(host); err == nil {
				if o.Server != ip.String() || len(x.ServerIPs) != 1 || x.ServerIPs[0] != ip {
					t.Errorf("server %q, bypass %v, want %s", o.Server, x.ServerIPs, ip)
				}
			} else if o.Server != "198.51.100.9" || len(x.ServerIPs) != 2 {
				t.Errorf("server %q, bypass %v, want the IPv4 address and both", o.Server, x.ServerIPs)
			}

			var pretty bytes.Buffer
			_ = json.Indent(&pretty, x.Outbound, "", "  ")
			path := filepath.Join(goldenDir, "proxy-"+name+".json")
			if *update {
				if err := os.WriteFile(path, append(pretty.Bytes(), '\n'), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("golden missing (go test -update): %v", err)
			}
			if !bytes.Equal(bytes.TrimSpace(want), pretty.Bytes()) {
				t.Errorf("golden mismatch\n got: %s", pretty.Bytes())
			}

			if binErr != nil {
				return // pinned sing-box not fetched (go run ./tools/fetchengines)
			}
			cfg, err := Compile(Input{Exit: x, Plan: policy.Plan{AllowLocalNetwork: true}})
			if err != nil {
				t.Fatal(err)
			}
			cp := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(cp, cfg, 0o600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(pinnedBinary, "check", "-c", cp).CombinedOutput(); err != nil || strings.Contains(string(out), "WARN") {
				t.Errorf("sing-box check: %v\n%s", err, out)
			}
		})
	}
}

func TestProxyPrepareErrors(t *testing.T) {
	p, secrets := proxyProfile(t, filepath.Join(sharelinkDir, "trojan-ws-default-tls.txt"))
	var s profile.ProxySettings
	_ = json.Unmarshal(p.Settings, &s)

	unknown := p
	s2 := s
	s2.Server = "unknown.example"
	unknown.Settings, _ = json.Marshal(s2)
	_, err := NewProxy(fakeResolve).Prepare(context.Background(), unknown, secrets)
	if engine.CodeOf(err) != engine.ServerUnreachable {
		t.Errorf("unresolvable server: %v, want SERVER_UNREACHABLE", err)
	}
	if _, err := NewProxy(fakeResolve).Prepare(context.Background(), p, engine.Secrets{}); engine.CodeOf(err) != engine.EngineStartFailed {
		t.Errorf("missing password: %v", err)
	}
	other := p
	other.Protocol = profile.OpenVPN
	if _, err := NewProxy(fakeResolve).Prepare(context.Background(), other, secrets); err == nil {
		t.Error("an OpenVPN profile prepared as a proxy")
	}
}

// The link's server name stays the TLS name and the Host header when the link sets neither.
func TestProxyOutboundKeepsServerName(t *testing.T) {
	p, secrets := proxyProfile(t, filepath.Join(sharelinkDir, "trojan-ws-default-tls.txt"))
	x, err := NewProxy(fakeResolve).Prepare(context.Background(), p, secrets)
	if err != nil {
		t.Fatal(err)
	}
	var o struct {
		TLS struct {
			ServerName string `json:"server_name"`
		}
		Transport struct{ Headers map[string]string }
	}
	_ = json.Unmarshal(x.Outbound, &o)
	if o.TLS.ServerName != "t.example.com" || o.Transport.Headers["Host"] != "t.example.com" {
		t.Errorf("server name %q, Host %q, want t.example.com", o.TLS.ServerName, o.Transport.Headers["Host"])
	}
}
