package singbox

import (
	"encoding/json"
	"errors"
	"net/netip"
	"path/filepath"
	"strings"

	"splitway/internal/engine"
	"splitway/internal/policy"
	"splitway/internal/rules"
)

// TunName is the alias of the data-plane TUN adapter (also used by the WFP planner).
const TunName = "Splitway-Rules"

// TUN addresses. System DNS is left alone: strict_route makes sing-box block DNS sent around
// the TUN on Windows (research R1); verified by quickstart V8.
const (
	tunIPv4 = "198.18.0.1/30" // RFC 2544 benchmark range: never a LAN, never in policy.LocalRanges
	tunIPv6 = "fdfe:dcba:9876::1/126"
)

// TunPrefix is the TUN's IPv4 subnet; a socket whose source falls in it goes through the TUN.
var TunPrefix = netip.MustParsePrefix(tunIPv4).Masked()

// TunPrefix6 identifies the IPv6 side of the same TUN.
var TunPrefix6 = netip.MustParsePrefix(tunIPv6).Masked()

// Input is everything the compiler needs for one connection.
type Input struct {
	StartupLog bool // emit the process-local readiness message
	// LiveRules keeps mutable whitelist destinations in watched files.
	// The Linux service separately protects its physical LAN exceptions.
	LiveRules  bool
	ProxyStats bool // request the private stats pipe for proxy exits only
	Exit       engine.Exit
	Plan       policy.Plan
	LocalDNS   []netip.Addr // the physical network's resolvers, for names the policy bypasses (FR-014)
	RuleDir    string       // absolute directory of the rule-set files (WriteRuleSets); unused in mode off
}

// No token, port or session ID here: the inherited pipes are process-local,
// and the same connection must compile to identical bytes for plane reuse.
const proxyStatsConfig = `{"v2ray_api":{"listen":"splitway-stdio","stats":{"enabled":true,"outbounds":["vpn"]}}}`

type config struct {
	Log          logCfg          `json:"log"`
	DNS          dnsCfg          `json:"dns"`
	Inbounds     []inbound       `json:"inbounds"`
	Outbounds    []any           `json:"outbounds"` // outbound or an exit's raw json.RawMessage
	Route        routeCfg        `json:"route"`
	Experimental json.RawMessage `json:"experimental,omitempty"`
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
	Action           string   `json:"action"`
	Protocol         string   `json:"protocol,omitempty"`
	IPVersion        int      `json:"ip_version,omitempty"`
	RuleSet          []string `json:"rule_set,omitempty"`
	IPCIDR           []string `json:"ip_cidr,omitempty"`
	Outbound         string   `json:"outbound,omitempty"`
	ProcessPathRegex []string `json:"process_path_regex,omitempty"`
	Invert           bool     `json:"invert,omitempty"`
	NoDrop           bool     `json:"no_drop,omitempty"`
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

	exclude := make([]string, 0, len(x.ServerIPs)+len(policy.LocalRanges))
	for _, ip := range x.ServerIPs {
		ip = ip.Unmap()
		exclude = append(exclude, netip.PrefixFrom(ip, ip.BitLen()).String())
	}
	must, err := in.Plan.Mandatory(x.DNS, x.Subnets)
	if err != nil {
		return nil, err
	}
	captured := must
	if in.LiveRules {
		captured = in.Plan.Captured(must)
	}
	local, err := policy.LocalBypass(captured)
	if err != nil {
		return nil, err
	}
	for _, p := range local {
		exclude = append(exclude, p.String())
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
	// Only the Windows supervisor waits for the child's startup message.
	if in.StartupLog {
		c.Log.Level = "info"
	}
	if in.ProxyStats && len(x.Outbound) > 0 {
		c.Experimental = json.RawMessage(proxyStatsConfig)
	}
	// Route exit networks before list-based bypass and before whitelist fallback.
	// Keep the IPv6 rejection ahead of any rule that could otherwise tunnel it.
	if in.Plan.Mode != rules.Off {
		if in.LiveRules {
			// Reserve the resolver and the exit's subnets statically; the
			// whitelist itself changes without replacing this configuration.
			must, err = (policy.Plan{}).Mandatory(x.DNS, x.Subnets)
			if err != nil {
				return nil, err
			}
		}
		protectRoutes(&c.Route, must)
	}
	if in.LiveRules || in.Plan.Mode == rules.Whitelist || len(x.Outbound) > 0 {
		routeResolvers(&c.Route, x.DNS, x.HasIPv6)
	}
	// Linux can lose process identity between socket lookup and reading
	// /proc (e.g. after exit or an in-place upgrade). Never let that flow
	// reach the unlisted action. Keep protected DNS routes ahead of this.
	if (in.LiveRules && in.Plan.Mode != rules.Off) || (len(in.Plan.Apps) > 0 && rules.IsUnixApp(in.Plan.Apps[0])) {
		c.Route.Rules = append(c.Route.Rules,
			routeRule{Action: "reject", ProcessPathRegex: []string{`^/.`}, Invert: true},
			routeRule{Action: "reject", ProcessPathRegex: []string{` [(]deleted[)]$`}},
		)
	}
	switch in.Plan.Mode {
	case rules.Blacklist:
		listRoute(&c.Route, in.RuleDir, "bypass")
		if x.HasIPv6 {
			appsIPv4Only(&c.Route, in.RuleDir)
		}
		splitDNS(&c, in.LocalDNS, in.RuleDir, false)
	case rules.Whitelist:
		listRoute(&c.Route, in.RuleDir, "vpn")
		c.Route.Final = "bypass"
		splitDNS(&c, in.LocalDNS, in.RuleDir, true)
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}
