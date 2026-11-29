package windows

import (
	"fmt"
	"net/netip"
	"slices"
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

// DefaultDNS returns the DNS servers of the adapter Windows would use for internet traffic (the
// best route to a public address; nothing is sent), unless it is one of exclude (this app's TUN
// and exit adapters). IPv4 servers come first; nil if none is found.
func DefaultDNS(exclude ...string) []netip.Addr {
	var idx uint32
	if err := win.GetBestInterfaceEx(&win.SockaddrInet4{Addr: [4]byte{1, 1, 1, 1}}, &idx); err != nil {
		return nil
	}
	size := uint32(16 << 10)
	var buf []byte
	for range 3 {
		buf = make([]byte, size)
		err := win.GetAdaptersAddresses(win.AF_UNSPEC, win.GAA_FLAG_SKIP_ANYCAST|win.GAA_FLAG_SKIP_MULTICAST,
			0, (*win.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size) //nolint:gosec // buffer owned by Go, sized by the call
		if err == nil {
			break
		}
		if err != win.ERROR_BUFFER_OVERFLOW {
			return nil
		}
	}
	var best *win.IpAdapterAddresses
	for a := (*win.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); a != nil; a = a.Next { //nolint:gosec // see above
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

func sockaddrIP(s win.SocketAddress) (netip.Addr, bool) {
	if s.Sockaddr == nil {
		return netip.Addr{}, false
	}
	a, ok := netip.AddrFromSlice(s.IP())
	return a.Unmap(), ok
}
