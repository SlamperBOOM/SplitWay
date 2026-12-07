// Package wfp plans and applies the kill-switch filters (research R5). Plan is pure; only
// apply touches the Windows Filtering Platform.
package wfp

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"customvpnclient/internal/platform/windows"
)

// Input describes the connected state the filters must protect.
type Input struct {
	SidecarApps       []string // absolute paths of engine executables allowed to use the physical network
	TunInterface      string   // data-plane TUN adapter alias; user traffic may leave only through it
	AllowLocalNetwork bool     // FR-021
	ExitHasIPv6       bool     // FR-015: without IPv6 at the exit, IPv6 never enters the TUN
	// ProbeTargets are the profiles' server addresses: ICMP echo requests may go to them for the
	// latency check (FR-017), and nothing else. Not bound to vpnsvc.exe: echo requests sent with
	// IcmpSendEcho2 did not match an application condition (003 lab run, T084).
	ProbeTargets []netip.Addr
}

// DHCPClient is the executable that hosts the Windows DHCP client service: the DHCP permits
// match only its traffic (003 US7), so no other program can use ports 68 or 546 to leave.
var DHCPClient = filepath.Join(systemRoot(), "System32", "svchost.exe")

func systemRoot() string {
	if r := os.Getenv("SystemRoot"); r != "" {
		return r
	}
	return `C:\Windows`
}

// Weights inside this app's sublayer: the highest matching filter wins.
const (
	BlockWeight  uint8 = 0
	PermitWeight uint8 = 10
)

var (
	localV4 = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "224.0.0.0/4", "255.255.255.255/32"}
	localV6 = []string{"fe80::/10", "fc00::/7", "ff00::/8"}
)

// Plan returns the filters: permit sidecars, loopback, DHCP, the TUN interface, and (if
// allowed) the local network; block everything else. Since every user flow enters the TUN,
// this makes a direct leak impossible whichever way the policy routes it (FR-016).
func Plan(in Input) ([]windows.Filter, error) {
	if len(in.SidecarApps) == 0 {
		return nil, errors.New("wfp: at least one sidecar executable is required")
	}
	if in.TunInterface == "" {
		return nil, errors.New("wfp: TUN interface is required")
	}
	seen := map[string]bool{}
	for _, p := range in.SidecarApps {
		if len(p) < 3 || p[1] != ':' || p[2] != '\\' {
			return nil, fmt.Errorf("wfp: sidecar path %q is not absolute", p)
		}
		if seen[strings.ToLower(p)] {
			return nil, fmt.Errorf("wfp: duplicate sidecar path %q", p)
		}
		seen[strings.ToLower(p)] = true
	}

	var fs []windows.Filter
	permit := func(name string, v6 bool, f windows.Filter) {
		f.Name, f.Action, f.IPv6, f.Weight = name, windows.Permit, v6, PermitWeight
		fs = append(fs, f)
	}
	for _, v6 := range []bool{false, true} {
		fam := map[bool]string{false: "v4", true: "v6"}[v6]
		for i, app := range in.SidecarApps {
			permit(fmt.Sprintf("permit sidecar %d %s", i, fam), v6, windows.Filter{AppPath: app})
		}
		permit("permit loopback "+fam, v6, windows.Filter{Loopback: true})
		if !v6 || in.ExitHasIPv6 {
			permit("permit tun "+fam, v6, windows.Filter{Interface: in.TunInterface})
		}
	}
	permit("permit dhcp v4", false, windows.Filter{Protocol: 17, LocalPort: 68, RemotePort: 67, AppPath: DHCPClient})
	permit("permit dhcp v6", true, windows.Filter{Protocol: 17, LocalPort: 546, RemotePort: 547, AppPath: DHCPClient})
	for i, a := range in.ProbeTargets {
		a = a.Unmap()
		if a.Is4() {
			permit(fmt.Sprintf("permit probe %d", i), false, windows.Filter{Remote: netip.PrefixFrom(a, 32), Protocol: 1, ICMPType: 8})
		} else {
			permit(fmt.Sprintf("permit probe %d", i), true, windows.Filter{Remote: netip.PrefixFrom(a, 128), Protocol: 58, ICMPType: 128})
		}
	}
	if in.AllowLocalNetwork {
		for _, p := range localV4 {
			permit("permit local "+p, false, windows.Filter{Remote: netip.MustParsePrefix(p)})
		}
		for _, p := range localV6 {
			permit("permit local "+p, true, windows.Filter{Remote: netip.MustParsePrefix(p)})
		}
	}
	fs = append(fs,
		windows.Filter{Name: "block all v4", Action: windows.Block, Weight: BlockWeight},
		windows.Filter{Name: "block all v6", Action: windows.Block, IPv6: true, Weight: BlockWeight})
	return fs, nil
}
