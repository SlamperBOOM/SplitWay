//go:build windows

package awg

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/amnezia-vpn/amneziawg-go/v3/conn"
	"github.com/amnezia-vpn/amneziawg-go/v3/device"
	"github.com/amnezia-vpn/amneziawg-go/v3/tun"
	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

// tunnel is the in-process AmneziaWG device (research R1). Behind an interface so the adapter
// is tested without administrator rights or a Wintun driver.
type tunnel interface {
	// Up creates the adapter, applies the UAPI config, brings the device up and sets the
	// adapter addresses. On error everything it opened is closed again.
	Up(ctx context.Context, name string, mtu int, uapi string, addrs []netip.Prefix) error
	// Stats reports the peer's cumulative byte counters, handshakes and keepalives included.
	Stats() (rx, tx uint64, err error)
	// Close stops the device; Wintun removes the adapter with it.
	Close() error
}

// awgTunnel is the real tunnel on amneziawg-go and Wintun.
type awgTunnel struct {
	dev *device.Device
}

// adapterGUID is fixed so every reconnect gets the same interface LUID and index, as
// amneziawg-windows did for 0.1.x: with a random GUID the data plane lost its bound exit on
// every reconnect (002 lab run 2, 2026-12-02).
var adapterGUID = windows.GUID{Data1: 0x6b1f2d3c, Data2: 0x4a5e, Data3: 0x4c7b, Data4: [8]byte{0x9d, 0x21, 0x0c, 0x5a, 0x77, 0x3e, 0x41, 0x02}}

func (t *awgTunnel) Up(ctx context.Context, name string, mtu int, uapi string, addrs []netip.Prefix) error {
	// Windows can time out installing the Wintun device right after a reinstall (problem code
	// 0x1F, 003 final lab run 2026-12-08); a later attempt succeeds, so try again a few times.
	var td tun.Device
	var err error
	for attempt := 1; ; attempt++ {
		if td, err = tun.CreateTUNWithRequestedGUID(name, &adapterGUID, mtu); err == nil {
			break
		}
		if attempt == createAttempts || ctx.Err() != nil {
			return fmt.Errorf("create adapter %s: %w", name, err)
		}
		slog.Default().Warn("amneziawg adapter not created, retrying", "attempt", attempt, "err", err)
		select {
		case <-ctx.Done():
			return fmt.Errorf("create adapter %s: %w", name, err)
		case <-time.After(2 * time.Second):
		}
	}
	log := slog.Default()
	// Errors only: verbose lines would describe every handshake; neither level prints keys.
	logger := &device.Logger{
		Verbosef: device.DiscardLogf,
		Errorf:   func(f string, a ...any) { log.Error("amneziawg: " + fmt.Sprintf(f, a...)) },
	}
	// Not NewDefaultBind: its WinRIO ring drops datagrams over 2016 bytes ("short buffer"), and
	// the 3.1 padding and trailers push full-MTU packets past that, stalling TCP (002 lab run 4).
	dev := device.NewDevice(td, conn.NewStdNetBind(), logger) // owns td from here
	fail := func(step string, err error) error {
		dev.Close()
		return fmt.Errorf("%s: %w", step, err)
	}
	if err := dev.IpcSet(uapi); err != nil {
		return fail("apply config", err)
	}
	if err := dev.Up(); err != nil {
		return fail("device up", err)
	}
	luid := winipcfg.LUID(td.(*tun.NativeTun).LUID())
	if err := luid.SetIPAddresses(addrs); err != nil {
		return fail("set addresses", err)
	}
	// CreateTUN's mtu is the device's own; Windows keeps Wintun's huge default, so TCP sent
	// oversized segments that padding pushed past what the bind can send (5 s stalls, 002 run 5).
	// amneziawg-windows set 1420 (physical 1500 minus 80) unless the profile names one.
	// Prepare picks the MTU from the link when the profile has none (003 US7); 1420 is the
	// fallback. shortcut: no monitor for a link MTU that changes while connected.
	if mtu <= 0 {
		mtu = 1420
	}
	for _, family := range []winipcfg.AddressFamily{windows.AF_INET, windows.AF_INET6} {
		ipif, err := luid.IPInterface(family)
		if err != nil {
			continue // IPv6 can be unbound on the adapter
		}
		ipif.NLMTU = uint32(mtu) // #nosec G115 -- profile MTU is validated (576-9000)
		if err := ipif.Set(); err != nil {
			return fail("set MTU", err)
		}
	}
	t.dev = dev
	// Wintun queues an async sweep of "orphaned" adapters after every create and close; it also
	// removes sing-box's TUN while that is still being installed (002 lab run 4: removed 0.4 s
	// after this point). Let it finish before the data plane creates its TUN.
	// shortcut: fixed wait, Wintun offers no completion signal; revisit if AWG connects get slow.
	time.Sleep(orphanSweep)
	return nil
}

const orphanSweep = 1500 * time.Millisecond

const createAttempts = 3

func (t *awgTunnel) Stats() (uint64, uint64, error) {
	if t.dev == nil {
		return 0, 0, fmt.Errorf("device closed")
	}
	s, err := t.dev.IpcGet()
	if err != nil {
		return 0, 0, err
	}
	return parseStats(s)
}

func (t *awgTunnel) Close() error {
	if t.dev != nil {
		t.dev.Close()
		t.dev = nil
	}
	return nil
}

// parseStats reads the single peer's byte counters from UAPI get output.
func parseStats(uapi string) (rx, tx uint64, err error) {
	sc := bufio.NewScanner(strings.NewReader(uapi))
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), "=")
		switch k {
		case "rx_bytes":
			rx, err = strconv.ParseUint(v, 10, 64)
		case "tx_bytes":
			tx, err = strconv.ParseUint(v, 10, 64)
		}
		if err != nil {
			return 0, 0, fmt.Errorf("uapi %s: %w", k, err)
		}
	}
	return rx, tx, nil
}
