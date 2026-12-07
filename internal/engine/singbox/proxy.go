package singbox

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"strings"
	"sync"

	"customvpnclient/internal/engine"
	"customvpnclient/internal/profile"
)

// ProxyDNS is the exit resolver of proxy profiles, asked over TCP through the outbound.
var ProxyDNS = netip.MustParseAddr("1.1.1.1")

// Proxy is the adapter for VLESS, VMess, Trojan, Shadowsocks and Hysteria2 profiles (003 US10): the
// protocol runs as an outbound of the data-plane sing-box, so there is no process of its own.
// Start returns at once; a server that stops answering shows up as failing traffic only.
// shortcut: no traffic counters and no drop events; read them from sing-box's API if users need them.
type Proxy struct {
	// Resolve looks up the server name; nil uses the system resolver.
	Resolve func(ctx context.Context, host string) ([]netip.Addr, error)

	mu     sync.Mutex
	exit   *engine.Exit
	events chan engine.Event
}

// NewProxy returns a proxy adapter.
func NewProxy(resolve func(ctx context.Context, host string) ([]netip.Addr, error)) *Proxy {
	return &Proxy{Resolve: resolve, events: make(chan engine.Event)}
}

// Prepare resolves the server and builds the outbound. The server's addresses bypass the
// tunnel; the outbound dials one of them and keeps the name for TLS and the Host header.
func (a *Proxy) Prepare(ctx context.Context, p profile.Profile, secrets engine.Secrets) (engine.Exit, error) {
	ob, ips, err := a.build(ctx, p, secrets)
	if err != nil {
		return engine.Exit{}, err
	}
	x := engine.Exit{Outbound: ob, DNS: []netip.Addr{ProxyDNS}, ServerIPs: ips}
	a.mu.Lock()
	a.exit = &x
	a.mu.Unlock()
	return x, nil
}

// Outbound builds the profile's outbound for the latency check (engine.Outbounder).
func (a *Proxy) Outbound(ctx context.Context, p profile.Profile, secrets engine.Secrets) (json.RawMessage, error) {
	ob, _, err := a.build(ctx, p, secrets)
	return ob, err
}

func (a *Proxy) build(ctx context.Context, p profile.Profile, secrets engine.Secrets) (json.RawMessage, []netip.Addr, error) {
	var s profile.ProxySettings
	if err := json.Unmarshal(p.Settings, &s); err != nil || s.Server == "" {
		return nil, nil, engine.Errorf(engine.EngineStartFailed, "proxy profile settings cannot be read")
	}
	ips, err := a.lookup(ctx, s.Server)
	if err != nil || len(ips) == 0 {
		return nil, nil, engine.Errorf(engine.ServerUnreachable, "cannot resolve the proxy server "+s.Server)
	}
	ob, err := proxyOutbound(p.Protocol, s, secrets, pick(ips))
	if err != nil {
		return nil, nil, engine.Errorf(engine.EngineStartFailed, err.Error())
	}
	return ob, ips, nil
}

// Start returns the prepared exit: the outbound starts with the data plane.
func (a *Proxy) Start(context.Context) (engine.Exit, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.exit == nil {
		return engine.Exit{}, engine.Errorf(engine.EngineStartFailed, "proxy adapter not prepared")
	}
	return *a.exit, nil
}

// Stop has nothing to stop.
func (a *Proxy) Stop(context.Context) error { return nil }

// Events never fires.
func (a *Proxy) Events() <-chan engine.Event { return a.events }

func (a *Proxy) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip.Unmap()}, nil
	}
	if a.Resolve != nil {
		return a.Resolve(ctx, host)
	}
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// pick prefers IPv4: the exit carries IPv4 only (Exit.HasIPv6 false), and IPv4 is what most
// networks route.
func pick(ips []netip.Addr) netip.Addr {
	for _, ip := range ips {
		if ip.Unmap().Is4() {
			return ip.Unmap()
		}
	}
	return ips[0]
}

type proxyOut struct {
	Type           string        `json:"type"`
	Tag            string        `json:"tag"`
	Server         string        `json:"server"`
	ServerPort     uint16        `json:"server_port"`
	UUID           string        `json:"uuid,omitempty"`
	Password       string        `json:"password,omitempty"`
	Method         string        `json:"method,omitempty"`
	Flow           string        `json:"flow,omitempty"`
	Security       string        `json:"security,omitempty"`
	AlterID        int           `json:"alter_id,omitempty"`
	PacketEncoding string        `json:"packet_encoding,omitempty"`
	Obfs           *obfsOut      `json:"obfs,omitempty"`
	TLS            *tlsOut       `json:"tls,omitempty"`
	Transport      *transportOut `json:"transport,omitempty"`
}

type obfsOut struct {
	Type     string `json:"type"`
	Password string `json:"password"`
}

type tlsOut struct {
	Enabled    bool        `json:"enabled"`
	ServerName string      `json:"server_name,omitempty"`
	Insecure   bool        `json:"insecure,omitempty"`
	ALPN       []string    `json:"alpn,omitempty"`
	UTLS       *utlsOut    `json:"utls,omitempty"`
	Reality    *realityOut `json:"reality,omitempty"`
}

type utlsOut struct {
	Enabled     bool   `json:"enabled"`
	Fingerprint string `json:"fingerprint"`
}

type realityOut struct {
	Enabled   bool   `json:"enabled"`
	PublicKey string `json:"public_key"`
	ShortID   string `json:"short_id,omitempty"`
}

type transportOut struct {
	Type                string            `json:"type"`
	Path                string            `json:"path,omitempty"`
	Headers             map[string]string `json:"headers,omitempty"`
	Host                []string          `json:"host,omitempty"`
	ServiceName         string            `json:"service_name,omitempty"`
	MaxEarlyData        int               `json:"max_early_data,omitempty"`
	EarlyDataHeaderName string            `json:"early_data_header_name,omitempty"`
}

// proxyOutbound is the sing-box 1.14 outbound tagged "vpn" (contracts/sharelinks.md).
func proxyOutbound(proto profile.Protocol, s profile.ProxySettings, secrets engine.Secrets, server netip.Addr) (json.RawMessage, error) {
	o := proxyOut{Tag: "vpn", Server: server.String(), ServerPort: s.Port}
	// The name the link gave: TLS server name and Host header when the link sets none.
	name := ""
	if _, err := netip.ParseAddr(s.Server); err != nil {
		name = s.Server
	}
	switch proto {
	case profile.VLESS:
		o.Type, o.UUID, o.Flow, o.PacketEncoding = "vless", secrets[profile.SecretUUID], s.Flow, "xudp"
	case profile.VMess:
		o.Type, o.UUID, o.Security, o.AlterID = "vmess", secrets[profile.SecretUUID], s.Cipher, s.AlterID
	case profile.Trojan:
		o.Type, o.Password = "trojan", secrets[profile.SecretPassword]
	case profile.Shadowsocks:
		o.Type, o.Method, o.Password = "shadowsocks", s.Method, secrets[profile.SecretPassword]
	case profile.Hysteria2:
		o.Type, o.Password = "hysteria2", secrets[profile.SecretPassword]
		if s.Obfs != "" {
			if secrets[profile.SecretObfsPassword] == "" {
				return nil, engine.Errorf(engine.EngineStartFailed, "the profile's obfuscation password is missing")
			}
			o.Obfs = &obfsOut{Type: s.Obfs, Password: secrets[profile.SecretObfsPassword]}
		}
	default:
		return nil, engine.Errorf(engine.EngineStartFailed, "not a proxy profile")
	}
	if o.UUID == "" && o.Password == "" {
		return nil, engine.Errorf(engine.EngineStartFailed, "the profile's user id or password is missing")
	}
	if s.Security == "tls" || s.Security == "reality" {
		t := &tlsOut{Enabled: true, ServerName: s.SNI, Insecure: s.Insecure, ALPN: s.ALPN}
		if t.ServerName == "" {
			t.ServerName = name
		}
		if s.Fingerprint != "" {
			t.UTLS = &utlsOut{Enabled: true, Fingerprint: s.Fingerprint}
		}
		if s.Security == "reality" {
			t.Reality = &realityOut{Enabled: true, PublicKey: s.RealityPublicKey, ShortID: s.RealityShortID}
		}
		o.TLS = t
	}
	host := s.Host
	if host == "" {
		host = name
	}
	switch s.Transport {
	case "ws":
		o.Transport = &transportOut{Type: "ws", Path: s.Path}
		if host != "" {
			o.Transport.Headers = map[string]string{"Host": host}
		}
		if s.EarlyData > 0 {
			o.Transport.MaxEarlyData, o.Transport.EarlyDataHeaderName = s.EarlyData, "Sec-WebSocket-Protocol"
		}
	case "grpc":
		o.Transport = &transportOut{Type: "grpc", ServiceName: s.ServiceName}
	case "http":
		o.Transport = &transportOut{Type: "http", Path: s.Path}
		for _, h := range strings.Split(host, ",") {
			if h = strings.TrimSpace(h); h != "" {
				o.Transport.Host = append(o.Transport.Host, h)
			}
		}
	}
	return json.Marshal(o) //nolint:gosec // G117: sing-box needs the user id or password in its config
}
