package singbox

import (
	"encoding/json"
	"errors"
	"net/netip"
	"path/filepath"
	"strings"

	"go4.org/netipx"

	"splitway/internal/engine"
	"splitway/internal/policy"
	"splitway/internal/rules"
)

// TunName is the alias of the data-plane TUN adapter (also used by the WFP planner).
const TunName = "Splitway-Rules"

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
type Input struct {
	Exit     engine.Exit
	Plan     policy.Plan
	LocalDNS []netip.Addr // the physical network's resolvers, for names the policy bypasses (FR-014)
	RuleDir  string       // absolute directory of the rule-set files (WriteRuleSets); unused in mode off
}

type config struct {
	Log       logCfg    `json:"log"`
	DNS       dnsCfg    `json:"dns"`
	Inbounds  []inbound `json:"inbounds"`
	Outbounds []any     `json:"outbounds"` // outbound or an exit's raw json.RawMessage
	Route     routeCfg  `json:"route"`
}

type logCfg struct {
	Level     string `json:"level"`
	Timestamp bool   `json:"timestamp"`
}

type dnsServer struct {
	Type   string `json:"type"`
	Tag    string `json:"tag"`
	Server string `json:"server"`
	Detour string `json:"detour,omitempty"`
}

type dnsRule struct {
	RuleSet  []string `json:"rule_set"`
	Server   string   `json:"server"`
	Strategy string   `json:"strategy,omitempty"`
}

type dnsCfg struct {
	Servers        []dnsServer `json:"servers"`
	Rules          []dnsRule   `json:"rules,omitempty"`
	Final          string      `json:"final"`
	Strategy       string      `json:"strategy,omitempty"`
	ReverseMapping bool        `json:"reverse_mapping,omitempty"`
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
	Action    string   `json:"action"`
	Protocol  string   `json:"protocol,omitempty"`
	IPVersion int      `json:"ip_version,omitempty"`
	RuleSet   []string `json:"rule_set,omitempty"`
	IPCIDR    []string `json:"ip_cidr,omitempty"`
	Outbound  string   `json:"outbound,omitempty"`
	NoDrop    bool     `json:"no_drop,omitempty"`
}

type ruleSetRef struct {
	Type   string `json:"type"`
	Tag    string `json:"tag"`
	Format string `json:"format"`
	Path   string `json:"path"`
}

type routeCfg struct {
	RuleSet               []ruleSetRef `json:"rule_set,omitempty"`
	Rules                 []routeRule  `json:"rules"`
	Final                 string       `json:"final"`
	AutoDetectInterface   bool         `json:"auto_detect_interface"`
	FindProcess           bool         `json:"find_process,omitempty"`
	DefaultDomainResolver string       `json:"default_domain_resolver,omitempty"`
}

// Compile returns the sing-box config for in. Traffic enters a strict TUN; the VPN server and
// (optionally) the local network stay outside it; everything else goes to the exit adapter via
// bind_interface (spikes S-1, S-3) or to the exit's own outbound (proxy protocols, 003 US10); DNS
// is answered by the exit's resolver through the tunnel.
func Compile(in Input) ([]byte, error) {
	x := in.Exit
	var tag struct{ Tag string }
	switch {
	case len(x.Outbound) > 0 && x.Interface != "":
		return nil, errors.New("singbox: exit has both an outbound and an interface")
	case len(x.Outbound) > 0 && (json.Unmarshal(x.Outbound, &tag) != nil || tag.Tag != "vpn"):
		return nil, errors.New(`singbox: exit outbound must be an object tagged "vpn"`)
	case len(x.Outbound) == 0 && x.Interface == "":
		return nil, errors.New("singbox: exit has no interface")
	case strings.ContainsAny(x.Interface, "\"\\\x00\r\n"):
		return nil, errors.New("singbox: invalid exit interface name")
	case len(x.DNS) == 0:
		return nil, errors.New("singbox: exit has no DNS server")
	case len(x.ServerIPs) == 0:
		return nil, errors.New("singbox: exit has no server address")
	case (in.Plan.Mode == rules.Blacklist || in.Plan.Mode == rules.Whitelist) && !filepath.IsAbs(in.RuleDir):
		return nil, errors.New("singbox: rule-set directory must be absolute")
	}

	exclude := make([]string, 0, len(x.ServerIPs)+len(localRanges))
	for _, ip := range x.ServerIPs {
		ip = ip.Unmap()
		exclude = append(exclude, netip.PrefixFrom(ip, ip.BitLen()).String())
	}
	if in.Plan.AllowLocalNetwork {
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

	rs := []routeRule{{Action: "sniff"}, {Action: "hijack-dns", Protocol: "dns"}}
	// A proxy outbound carries UDP in ways servers support unevenly; TCP DNS always works.
	dnsType := "udp"
	var vpn any = outbound{Type: "direct", Tag: "vpn", BindInterface: x.Interface}
	if len(x.Outbound) > 0 {
		dnsType, vpn = "tcp", x.Outbound
	}
	dns := dnsCfg{Final: "vpn-dns", Servers: []dnsServer{
		// shortcut: only the first exit resolver is used; add fallback servers if one proves flaky.
		{Type: dnsType, Tag: "vpn-dns", Server: x.DNS[0].String(), Detour: "vpn"},
	}}
	if !x.HasIPv6 {
		// FR-015: IPv6 still enters the TUN (it has an IPv6 address) and is refused there.
		rs = append(rs, routeRule{Action: "reject", IPVersion: 6})
		dns.Strategy = "ipv4_only"
	}

	c := config{
		Log: logCfg{Level: "warn", Timestamp: true},
		DNS: dns,
		Inbounds: []inbound{{
			Type: "tun", Tag: "tun-in", InterfaceName: TunName, Address: []string{tunIPv4, tunIPv6},
			AutoRoute: true, StrictRoute: true, RouteExcludeAddress: exclude,
		}},
		Outbounds: []any{vpn, outbound{Type: "direct", Tag: "bypass"}},
		Route:     routeCfg{Rules: rs, Final: "vpn", AutoDetectInterface: true},
	}
	switch in.Plan.Mode {
	case rules.Blacklist:
		listRoute(&c.Route, in.RuleDir, "bypass")
		if x.HasIPv6 {
			appsIPv4Only(&c.Route, in.RuleDir)
		}
		splitDNS(&c, in.LocalDNS, in.RuleDir, false)
	case rules.Whitelist:
		whitelistRoute(&c.Route, in.RuleDir, x.DNS[0])
		splitDNS(&c, in.LocalDNS, in.RuleDir, true)
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}
