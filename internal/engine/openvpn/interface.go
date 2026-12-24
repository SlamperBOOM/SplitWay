//go:build windows

package openvpn

import (
	"errors"
	"fmt"

	win "golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"

	"splitway/internal/platform/windows"
)

// ResetDCOAdapter clears tunnel configuration after OpenVPN has stopped. The caller has
// confirmed the adapter belongs to Splitway with tapctl list --hwid ovpn-dco.
func ResetDCOAdapter() error {
	id, err := windows.AliasToLUID(DCOAdapter)
	if err != nil {
		return err
	}
	luid := winipcfg.LUID(id)
	var errs []error
	addrs, err := winipcfg.GetUnicastIPAddressTable(win.AF_UNSPEC)
	if err != nil {
		errs = append(errs, err)
	}
	for _, addr := range addrs {
		if addr.InterfaceLUID == luid && !addr.Address.Addr().IsLinkLocalUnicast() {
			errs = append(errs, addr.Delete())
		}
	}
	routes, err := winipcfg.GetIPForwardTable2(win.AF_UNSPEC)
	if err != nil {
		errs = append(errs, err)
	}
	for _, route := range routes {
		if route.InterfaceLUID == luid && route.Protocol == winipcfg.RouteProtocolNetMgmt {
			errs = append(errs, route.Delete())
		}
	}
	errs = append(errs, luid.FlushDNS(win.AF_INET), luid.FlushDNS(win.AF_INET6))
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("reset %s: %w", DCOAdapter, err)
	}
	return nil
}
