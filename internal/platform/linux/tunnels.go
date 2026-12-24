package linux

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"strings"

	"splitway/internal/engine"
	"splitway/internal/engine/openvpn"
	"splitway/internal/engine/singbox"
	"splitway/internal/profile"
)

// ErrAuth is the only login diagnostic exposed to the desktop. Never forward
// the server's AUTH_FAILED text, which may contain private account details.
var ErrAuth = errors.New("AUTH_FAILED: Login rejected by the VPN server")

const exitName = "sw-vpn0"
const exitTable = "2322"
const exitPriority = "8999"

// The service resolves only actual remote endpoints. Neither an untrusted
// configuration nor an OpenVPN server can supply a file name or a command.
type resolver func(context.Context, string) ([]netip.Addr, error)

func firstIP(ips []netip.Addr, proto string) netip.Addr {
	for _, ip := range ips {
		if ip.Unmap().Is4() && !strings.Contains(proto, "6") {
			return ip.Unmap()
		}
	}
	for _, ip := range ips {
		if ip.Unmap().Is6() && !strings.Contains(proto, "4") {
			return ip.Unmap()
		}
	}
	return netip.Addr{}
}

func vpnExit(servers, dns []netip.Addr, addresses []netip.Prefix) (engine.Exit, error) {
	x := engine.Exit{ServerIPs: servers, Interface: exitName}
	has4 := false
	for _, p := range addresses {
		ip := p.Addr()
		if !ip.IsGlobalUnicast() || ip.Is4In6() || singbox.TunPrefix.Contains(ip) || singbox.TunPrefix6.Contains(ip) || p.Bits() == 0 {
			return engine.Exit{}, errProfile
		}
		x.HasIPv6 = x.HasIPv6 || ip.Is6()
		has4 = has4 || ip.Is4()
		x.Subnets = append(x.Subnets, p.Masked())
	}
	if !has4 {
		return engine.Exit{}, errProfile
	}
	for _, a := range dns {
		a = a.Unmap()
		if !a.IsGlobalUnicast() || singbox.TunPrefix.Contains(a) || singbox.TunPrefix6.Contains(a) {
			return engine.Exit{}, errProfile
		}
		if a.Is4() || x.HasIPv6 {
			x.DNS = append(x.DNS, a)
		}
	}
	if len(x.DNS) == 0 {
		x.DNS = []netip.Addr{singbox.ProxyDNS}
	}
	return x, nil
}

func openVPNInput(ctx context.Context, p profile.Profile, values engine.Secrets, resolve resolver) (string, []netip.Addr, error) {
	var s profile.OpenVPNSettings
	if json.Unmarshal(p.Settings, &s) != nil {
		return "", nil, errProfile
	}
	text, err := openvpn.BuildConfig(s, values)
	if err != nil {
		return "", nil, errProfile
	}
	var b strings.Builder
	var ips []netip.Addr
	var block string
	remote := 0
	for line := range strings.Lines(text) {
		trimmed := strings.TrimSpace(line)
		if block != "" {
			if strings.HasPrefix(trimmed, "</") {
				if trimmed != "</"+block+">" {
					return "", nil, errProfile
				}
				block = ""
			}
			b.WriteString(line)
			continue
		}
		if strings.HasPrefix(trimmed, "<") && strings.HasSuffix(trimmed, ">") {
			block = trimmed[1 : len(trimmed)-1]
			b.WriteString(line)
			continue
		}
		f := strings.Fields(trimmed)
		if len(f) == 0 {
			continue
		}
		switch f[0] {
		case "remote":
			if remote >= len(s.Remotes) {
				return "", nil, errProfile
			}
			target := s.Remotes[remote]
			remote++
			addrs, err := resolve(ctx, target.Host)
			if err != nil {
				continue
			}
			ip := firstIP(addrs, target.Proto)
			if !ip.IsValid() {
				continue
			}
			ips = append(ips, ip)
			f[1] = ip.String()
			b.WriteString(strings.Join(f, " ") + "\n")
		case "dev", "verb", "mute", "auth-user-pass", "resolv-retry", "connect-retry", "connect-timeout":
			// The supervisor owns the device, credentials, retry and logging policy.
		case "http-proxy", "socks-proxy":
			// An untrusted profile must not point the privileged process at a
			// different endpoint (or cause a second DNS lookup after lockdown).
			return "", nil, errProfile
		default:
			b.WriteString(line)
		}
	}
	if len(ips) == 0 || block != "" || remote != len(s.Remotes) {
		return "", nil, errProfile
	}
	if s.UserPass {
		user, pass := values[profile.SecretUsername], values[profile.SecretPassword]
		for _, v := range []string{user, pass} {
			if strings.ContainsAny(v, "\x00\r\n") || strings.HasPrefix(strings.TrimSpace(v), "<") || len(v) > 255 {
				return "", nil, errProfile
			}
		}
		b.WriteString("<auth-user-pass>\n" + user + "\n" + pass + "\n</auth-user-pass>\n")
	}
	return b.String(), ips, nil
}

// Parse only the numeric addresses we need. Pushed route commands, file
// references, hooks, and server-supplied scripts are never executed.
func openVPNAddresses(line string) ([]netip.Prefix, []netip.Addr) {
	_, push, ok := strings.Cut(line, "PUSH_REPLY,")
	if !ok {
		return nil, nil
	}
	push, _, _ = strings.Cut(push, "'")
	var addrs []netip.Prefix
	var dns []netip.Addr
	for _, opt := range strings.Split(push, ",") {
		f := strings.Fields(opt)
		switch {
		case len(f) == 3 && f[0] == "ifconfig":
			ip, e := netip.ParseAddr(f[1])
			if e != nil || !ip.Is4() {
				continue
			}
			bits := 32
			if mask, e := netip.ParseAddr(f[2]); e == nil && mask.Is4() {
				m := mask.As4()
				if ones, size := net.IPMask(m[:]).Size(); size == 32 && ones >= 8 {
					bits = ones
				}
			}
			addrs = append(addrs, netip.PrefixFrom(ip, bits))
		case len(f) >= 2 && f[0] == "ifconfig-ipv6":
			if ip, e := netip.ParsePrefix(f[1]); e == nil && ip.Addr().Is6() {
				addrs = append(addrs, ip)
			}
		case len(f) == 3 && f[0] == "dhcp-option" && (f[1] == "DNS" || f[1] == "DNS6"):
			if a, e := netip.ParseAddr(f[2]); e == nil {
				dns = append(dns, a)
			}
		}
	}
	return addrs, dns
}
