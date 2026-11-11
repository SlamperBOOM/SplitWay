package windows

import (
	"fmt"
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
