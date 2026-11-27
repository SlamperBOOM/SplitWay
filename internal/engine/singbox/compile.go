package singbox

import (
	"encoding/json"
	"errors"
	"net/netip"
	"strings"

	"go4.org/netipx"

	"customvpnclient/internal/engine"
)

// TunName is the alias of the data-plane TUN adapter (also used by the WFP planner).
const TunName = "cvpn-tun"

// TUN addresses. System DNS is left alone: strict_route makes sing-box block DNS sent around
// the TUN on Windows (research R1); verified by quickstart V8.
const (
	tunIPv4 = "198.18.0.1/30" // RFC 2544 benchmark range: never a LAN, never in localRanges
	tunIPv6 = "fdfe:dcba:9876::1/126"
)

// TunPrefix is the TUN's IPv4 subnet; a socket whose source falls in it goes through the TUN.
var TunPrefix = netip.MustParsePrefix(tunIPv4).Masked()

// Private and link-local ranges kept off the TUN when the local network is allowed (FR-021).
// Same set as the WFP planner permits.
var localRanges = []string{
	"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "224.0.0.0/4", "255.255.255.255/32",
	"fe80::/10", "fc00::/7", "ff00::/8",
}

// Input is everything the compiler needs for one connection.
// shortcut: mode off only (US1); blacklist/whitelist rule sets arrive with US2 (T065, T076).
type Input struct {
	Exit              engine.Exit
	AllowLocalNetwork bool
}

type config struct {
	Log       logCfg     `json:"log"`
	DNS       dnsCfg     `json:"dns"`
	Inbounds  []inbound  `json:"inbounds"`
	Outbounds []outbound `json:"outbounds"`
	Route     routeCfg   `json:"route"`
}

type logCfg struct {
	Level     string `json:"level"`
	Timestamp bool   `json:"timestamp"`
}

type dnsServer struct {
	Type   string `json:"type"`
	Tag    string `json:"tag"`
	Server string `json:"server"`
	Detour string `json:"detour"`
}

type dnsCfg struct {
	Servers  []dnsServer `json:"servers"`
	Final    string      `json:"final"`
	Strategy string      `json:"strategy,omitempty"`
}

type inbound struct {
	Type                string   `json:"type"`
	Tag                 string   `json:"tag"`
	InterfaceName       string   `json:"interface_name"`
	Address             []string `json:"address"`
	AutoRoute           bool     `json:"auto_route"`
	StrictRoute         bool     `json:"strict_route"`
	RouteExcludeAddress []string `json:"route_exclude_address"`
}

type outbound struct {
	Type          string `json:"type"`
	Tag           string `json:"tag"`
	BindInterface string `json:"bind_interface,omitempty"`
}

type routeRule struct {
	Action    string `json:"action"`
	Protocol  string `json:"protocol,omitempty"`
	IPVersion int    `json:"ip_version,omitempty"`
}

type routeCfg struct {
	Rules               []routeRule `json:"rules"`
	Final               string      `json:"final"`
	AutoDetectInterface bool        `json:"auto_detect_interface"`
}

// Compile returns the sing-box config for in. Traffic enters a strict TUN; the VPN server and
// (optionally) the local network stay outside it; everything else goes to the exit adapter via
// bind_interface (spikes S-1, S-3); DNS is answered by the exit's resolver through the tunnel.
func Compile(in Input) ([]byte, error) {
	x := in.Exit
	switch {
	case len(x.Outbound) > 0:
		return nil, errors.New("singbox: outbound exits are not supported in v1")
	case x.Interface == "":
		return nil, errors.New("singbox: exit has no interface")
	case strings.ContainsAny(x.Interface, "\"\\\x00\r\n"):
		return nil, errors.New("singbox: invalid exit interface name")
	case len(x.DNS) == 0:
		return nil, errors.New("singbox: exit has no DNS server")
	case len(x.ServerIPs) == 0:
		return nil, errors.New("singbox: exit has no server address")
	}

	exclude := make([]string, 0, len(x.ServerIPs)+len(localRanges))
	for _, ip := range x.ServerIPs {
		ip = ip.Unmap()
		exclude = append(exclude, netip.PrefixFrom(ip, ip.BitLen()).String())
	}
	if in.AllowLocalNetwork {
		var b netipx.IPSetBuilder
		for _, r := range localRanges {
			b.AddPrefix(netip.MustParsePrefix(r))
		}
		// The exit resolver often lives in a private range (Amnezia: 172.29.172.254, OpenVPN:
		// 10.8.0.1) and is reachable only through the tunnel, so it is cut out of the exclusions.
		for _, d := range x.DNS {
			b.Remove(d.Unmap())
		}
		set, err := b.IPSet()
		if err != nil {
			return nil, err
		}
		for _, p := range set.Prefixes() {
			exclude = append(exclude, p.String())
		}
	}

	rules := []routeRule{{Action: "sniff"}, {Action: "hijack-dns", Protocol: "dns"}}
	dns := dnsCfg{Final: "vpn-dns", Servers: []dnsServer{
		// shortcut: only the first exit resolver is used; add fallback servers if one proves flaky.
		{Type: "udp", Tag: "vpn-dns", Server: x.DNS[0].String(), Detour: "vpn"},
	}}
	if !x.HasIPv6 {
		// FR-015: IPv6 still enters the TUN (it has an IPv6 address) and is refused there.
		rules = append(rules, routeRule{Action: "reject", IPVersion: 6})
		dns.Strategy = "ipv4_only"
	}

	c := config{
		Log: logCfg{Level: "warn", Timestamp: true},
		DNS: dns,
		Inbounds: []inbound{{
			Type: "tun", Tag: "tun-in", InterfaceName: TunName, Address: []string{tunIPv4, tunIPv6},
			AutoRoute: true, StrictRoute: true, RouteExcludeAddress: exclude,
		}},
		Outbounds: []outbound{
			{Type: "direct", Tag: "vpn", BindInterface: x.Interface},
			{Type: "direct", Tag: "bypass"},
		},
		Route: routeCfg{Rules: rules, Final: "vpn", AutoDetectInterface: true},
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}
