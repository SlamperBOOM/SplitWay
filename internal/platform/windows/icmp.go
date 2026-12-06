package windows

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"time"
	"unsafe"

	win "golang.org/x/sys/windows"
)

var (
	iphlpapi            = win.NewLazySystemDLL("iphlpapi.dll")
	procIcmpCreateFile  = iphlpapi.NewProc("IcmpCreateFile")
	procIcmp6CreateFile = iphlpapi.NewProc("Icmp6CreateFile")
	procIcmpCloseHandle = iphlpapi.NewProc("IcmpCloseHandle")
	procIcmpSendEcho2   = iphlpapi.NewProc("IcmpSendEcho2")
	procIcmp6SendEcho2  = iphlpapi.NewProc("Icmp6SendEcho2")
)

// ErrNoAnswer means the echo request timed out or the target answered with an error.
var ErrNoAnswer = errors.New("no answer")

// Ping sends one ICMP echo request to addr and returns the round-trip time. It uses the IP
// helper API, so it needs no raw socket; the request is sent by this process, which the kill
// switch permits for profile servers only (FR-017).
func Ping(ctx context.Context, addr netip.Addr, timeout time.Duration) (time.Duration, error) {
	if d, ok := ctx.Deadline(); ok && time.Until(d) < timeout {
		timeout = time.Until(d)
	}
	if timeout <= 0 {
		return 0, ErrNoAnswer
	}
	type result struct {
		rtt time.Duration
		err error
	}
	ch := make(chan result, 1)
	// The send call blocks for up to timeout and cannot be interrupted; ctx only stops the wait.
	go func() {
		rtt, err := ping(addr.Unmap(), timeout)
		ch <- result{rtt, err}
	}()
	select {
	case r := <-ch:
		return r.rtt, r.err
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

var payload = []byte("CustomVPNClient latency probe")

func ping(addr netip.Addr, timeout time.Duration) (time.Duration, error) {
	create := procIcmpCreateFile
	if addr.Is6() {
		create = procIcmp6CreateFile
	}
	h, _, err := create.Call()
	if win.Handle(h) == win.InvalidHandle {
		return 0, fmt.Errorf("icmp create: %w", err)
	}
	defer procIcmpCloseHandle.Call(h) //nolint:errcheck

	reply := make([]byte, 256+len(payload))
	ms := uintptr(max(timeout.Milliseconds(), 1)) //nolint:gosec // G115: a positive timeout in ms fits a DWORD
	if addr.Is4() {
		a := addr.As4()
		n, _, _ := procIcmpSendEcho2.Call(h, 0, 0, 0,
			uintptr(binary.LittleEndian.Uint32(a[:])),                      // IPAddr in network byte order in memory
			uintptr(unsafe.Pointer(&payload[0])), uintptr(len(payload)), 0, //nolint:gosec // Win32 call with pointers to live Go buffers
			uintptr(unsafe.Pointer(&reply[0])), uintptr(len(reply)), ms) //nolint:gosec // see above
		// ICMP_ECHO_REPLY: Address, Status, RoundTripTime (ULONG each), ...
		if n == 0 || binary.LittleEndian.Uint32(reply[4:]) != 0 {
			return 0, ErrNoAnswer
		}
		return time.Duration(binary.LittleEndian.Uint32(reply[8:])) * time.Millisecond, nil
	}
	var src, dst win.RawSockaddrInet6
	src.Family, dst.Family = win.AF_INET6, win.AF_INET6
	dst.Addr = addr.As16()
	n, _, _ := procIcmp6SendEcho2.Call(h, 0, 0, 0,
		uintptr(unsafe.Pointer(&src)), uintptr(unsafe.Pointer(&dst)), //nolint:gosec // Win32 call with pointers to live Go values
		uintptr(unsafe.Pointer(&payload[0])), uintptr(len(payload)), 0, //nolint:gosec // see above
		uintptr(unsafe.Pointer(&reply[0])), uintptr(len(reply)), ms) //nolint:gosec // see above
	// ICMPV6_ECHO_REPLY: IPV6_ADDRESS_EX (26 bytes, packed), then Status and RoundTripTime at
	// their natural 4-byte alignment: offsets 28 and 32.
	if n == 0 || binary.LittleEndian.Uint32(reply[28:]) != 0 {
		return 0, ErrNoAnswer
	}
	return time.Duration(binary.LittleEndian.Uint32(reply[32:])) * time.Millisecond, nil
}
