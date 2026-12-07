package awg

// WireGuard's overhead per packet: outer IP header (20 or 40 bytes), UDP (8) and the data
// message header with its tag (32).
const (
	overheadV4 = 20 + 8 + 32
	overheadV6 = 40 + 8 + 32
	defaultMTU = 1420 // wg-quick's default: fits a 1500 link over IPv6
	minMTU     = 1280 // the IPv6 minimum; the tunnel may carry IPv6
)

// TunnelMTU is the tunnel MTU for a profile without an MTU line (003 US7, FR-016): the link MTU
// to the server minus the overhead of the endpoint's address family, at most 1420 and at least
// 1280. An unknown link (0) gives 1420.
func TunnelMTU(linkMTU int, endpointIPv6 bool) int {
	if linkMTU <= 0 {
		return defaultMTU
	}
	over := overheadV4
	if endpointIPv6 {
		over = overheadV6
	}
	return max(minMTU, min(defaultMTU, linkMTU-over))
}
