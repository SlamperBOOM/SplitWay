package windows

import (
	"fmt"
	"net"
	"net/netip"
	"slices"
	"syscall"
	"unsafe"

	win "golang.org/x/sys/windows"
)

var procConvertInterfaceAliasToLuid = win.NewLazySystemDLL("iphlpapi.dll").NewProc("ConvertInterfaceAliasToLuid")

// AliasToLUID returns the LUID of the network adapter with this alias.
func AliasToLUID(alias string) (uint64, error) {
	p, err := win.UTF16PtrFromString(alias)
	if err != nil {
		return 0, err
	}
	var luid uint64
	r, _, _ := procConvertInterfaceAliasToLuid.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&luid))) //nolint:gosec // Win32 call with pointers to live Go values
	if r != 0 {
		return 0, fmt.Errorf("interface %q not found (error %d)", alias, r)
	}
	return luid, nil
}

// AdapterStats returns the received and sent byte counters of an adapter. Engine-neutral
// traffic source for exits whose own CLI cannot report it (spike S-1: awg.exe show fails).
func AdapterStats(alias string) (rx, tx uint64, err error) {
	luid, err := AliasToLUID(alias)
	if err != nil {
		return 0, 0, err
	}
	row := win.MibIfRow2{InterfaceLuid: luid}
	if err := win.GetIfEntry2Ex(win.MibIfEntryNormal, &row); err != nil {
		return 0, 0, err
	}
	return row.InOctets, row.OutOctets, nil
}

// AdapterUp reports whether the adapter exists and is operational (not disabled or unplugged).
func AdapterUp(alias string) bool {
	luid, err := AliasToLUID(alias)
	if err != nil {
		return false
	}
	row := win.MibIfRow2{InterfaceLuid: luid}
	return win.GetIfEntry2Ex(win.MibIfEntryNormal, &row) == nil && row.OperStatus == win.IfOperStatusUp
}

// LinkMTU returns the IP MTU of the interface Windows routes dst through (nothing is sent), or 0
// when it cannot tell. The AmneziaWG tunnel MTU follows it (003 US7).
func LinkMTU(dst netip.Addr) int {
	var sa win.Sockaddr
	family := uint16(win.AF_INET)
	if dst = dst.Unmap(); dst.Is4() {
		sa = &win.SockaddrInet4{Addr: dst.As4()}
	} else {
		sa, family = &win.SockaddrInet6{Addr: dst.As16()}, win.AF_INET6
	}
	var idx uint32
	if err := win.GetBestInterfaceEx(sa, &idx); err != nil {
		return 0
	}
	row := win.MibIpInterfaceRow{Family: family, InterfaceIndex: idx}
	if err := win.GetIpInterfaceEntry(&row); err != nil {
		return 0
	}
	return int(row.NlMtu)
}

// DefaultDNS returns the DNS servers of the adapter Windows would use for internet traffic (the
// best route to a public address; nothing is sent), unless it is one of exclude (this app's TUN
// and exit adapters). IPv4 servers come first; nil if none is found.
func DefaultDNS(exclude ...string) []netip.Addr {
	var idx uint32
	if err := win.GetBestInterfaceEx(&win.SockaddrInet4{Addr: [4]byte{1, 1, 1, 1}}, &idx); err != nil {
		return nil
	}
	first, err := adapterAddresses()
	if err != nil {
		return nil
	}
	var best *win.IpAdapterAddresses
	for a := first; a != nil; a = a.Next {
		if a.IfIndex == idx && !slices.Contains(exclude, win.UTF16PtrToString(a.FriendlyName)) {
			best = a
		}
	}
	if best == nil {
		return nil
	}
	var v4, v6 []netip.Addr
	for d := best.FirstDnsServerAddress; d != nil; d = d.Next {
		ip, ok := sockaddrIP(d.Address)
		switch {
		case !ok:
		case ip.Is4():
			v4 = append(v4, ip)
		case !netip.MustParsePrefix("fec0::/10").Contains(ip): // deprecated site-local defaults
			v6 = append(v6, ip)
		}
	}
	return append(v4, v6...)
}

// adapterAddresses returns the first entry of the GetAdaptersAddresses list; the entries live in
// a Go buffer that the returned pointer keeps alive.
func adapterAddresses() (*win.IpAdapterAddresses, error) {
	size := uint32(16 << 10)
	for range 3 {
		buf := make([]byte, size)
		first := (*win.IpAdapterAddresses)(unsafe.Pointer(&buf[0])) //nolint:gosec // buffer owned by Go, sized by the call
		err := win.GetAdaptersAddresses(win.AF_UNSPEC, win.GAA_FLAG_SKIP_ANYCAST|win.GAA_FLAG_SKIP_MULTICAST, 0, first, &size)
		if err == nil {
			return first, nil
		}
		if err != win.ERROR_BUFFER_OVERFLOW {
			return nil, err
		}
	}
	return nil, win.ERROR_BUFFER_OVERFLOW
}

// AdapterPrefixes returns the masked on-link prefixes of the adapter's unicast addresses: the
// tunnel's own subnets, which stay in the tunnel (004 FR-007). Link-local addresses are left out.
func AdapterPrefixes(alias string) ([]netip.Prefix, error) {
	first, err := adapterAddresses()
	if err != nil {
		return nil, err
	}
	for a := first; a != nil; a = a.Next {
		if win.UTF16PtrToString(a.FriendlyName) != alias {
			continue
		}
		var out []netip.Prefix
		for u := a.FirstUnicastAddress; u != nil; u = u.Next {
			// Link-local (fe80::/64) is the same on every adapter: it is not the tunnel's own.
			if ip, ok := sockaddrIP(u.Address); ok && !ip.IsLinkLocalUnicast() {
				if p, err := ip.Prefix(int(u.OnLinkPrefixLength)); err == nil {
					out = append(out, p)
				}
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("interface %q not found", alias)
}

func sockaddrIP(s win.SocketAddress) (netip.Addr, bool) {
	if s.Sockaddr == nil {
		return netip.Addr{}, false
	}
	a, ok := netip.AddrFromSlice(s.IP())
	return a.Unmap(), ok
}

// ipUnicastIf is IP_UNICAST_IF / IPV6_UNICAST_IF: send through this interface only.
const ipUnicastIf = 31

// BindControl returns a net.Dialer Control function that sends only through the adapter with
// this alias. The adapter needs a route, which the exit route provides (spikes S-1, S-3).
func BindControl(alias string) (func(network, address string, c syscall.RawConn) error, error) {
	i, err := net.InterfaceByName(alias)
	if err != nil {
		return nil, err
	}
	return func(network, _ string, c syscall.RawConn) error {
		var serr error
		err := c.Control(func(fd uintptr) {
			h := win.Handle(fd)
			if network == "udp6" || network == "tcp6" {
				serr = win.SetsockoptInt(h, win.IPPROTO_IPV6, ipUnicastIf, i.Index)
				return
			}
			// IPv4 takes the index in network byte order.
			idx := uint32(i.Index) //nolint:gosec // interface indexes are 32-bit
			serr = win.SetsockoptInt(h, win.IPPROTO_IP, ipUnicastIf, int(idx>>24|idx>>8&0xff00|idx<<8&0xff0000|idx<<24))
		})
		if err != nil {
			return err
		}
		return serr
	}, nil
}
