package windows

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	ole "github.com/go-ole/go-ole"
	win "golang.org/x/sys/windows"
)

var networkListManager = ole.NewGUID("{DCB00C01-570F-4A9B-8D69-199FDBA5723B}")
var iidNetworkListManager = ole.NewGUID("{DCB00000-570F-4A9B-8D69-199FDBA5723B}")

// These vtable slots follow the interfaces in the Windows SDK's netlistmgr.h.
const (
	nlmGetNetworks           = 7
	nlmNext                  = 8 // IEnumNetworks and IEnumNetworkConnections
	nlmGetName               = 7
	nlmSetName               = 8
	nlmGetNetworkConnections = 13 // INetwork
	nlmGetAdapterID          = 12 // INetworkConnection
)

// RenameNetworkProfile sets the display name of an active Windows network belonging to alias.
func RenameNetworkProfile(alias, name string) error {
	luid, err := AliasToLUID(alias)
	if err != nil {
		return err
	}
	row := win.MibIfRow2{InterfaceLuid: luid}
	if err := win.GetIfEntry2Ex(win.MibIfEntryNormal, &row); err != nil {
		return err
	}
	return withNetworkProfile(row.InterfaceGuid, func(network *ole.IUnknown) error {
		current, err := networkProfileName(network)
		if err != nil || current == name {
			return err
		}
		bstr := ole.SysAllocString(name)
		if bstr == nil {
			return errors.New("allocate network profile name")
		}
		defer func() { _ = ole.SysFreeString(bstr) }()
		return nlmCall(network, nlmSetName, unsafe.Pointer(bstr)) //nolint:gosec // Windows NLM COM ABI, synchronous call with live storage
	})
}

func withNetworkProfile(adapter win.GUID, use func(*ole.IUnknown) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil {
		// S_FALSE means COM was already initialized in the same mode and must still be balanced.
		if comErr, ok := err.(*ole.OleError); !ok || comErr.Code() != 1 {
			return err
		}
	}
	defer ole.CoUninitialize()
	manager, err := ole.CreateInstance(networkListManager, iidNetworkListManager)
	if err != nil {
		return err
	}
	defer manager.Release()
	var networks *ole.IUnknown
	const connectedNetworks = 1                                                                                                                               // NLM_ENUM_NETWORK_CONNECTED
	hr, _, _ := syscall.SyscallN(nlmMethod(manager, nlmGetNetworks), uintptr(unsafe.Pointer(manager)), connectedNetworks, uintptr(unsafe.Pointer(&networks))) //nolint:gosec // Windows NLM COM ABI, synchronous call with live storage
	if hr != 0 {
		return ole.NewError(hr)
	}
	defer networks.Release()
	for {
		network, err := nextNLM(networks)
		if err != nil {
			return err
		}
		if network == nil {
			return errors.New("no connected Windows network profile for the adapter")
		}
		match, err := networkUsesOnlyAdapter(network, adapter)
		if err == nil && match {
			defer network.Release()
			return use(network)
		}
		network.Release()
		if err != nil {
			return err
		}
	}
}

func networkUsesOnlyAdapter(network *ole.IUnknown, adapter win.GUID) (bool, error) {
	var connections *ole.IUnknown
	if err := nlmCall(network, nlmGetNetworkConnections, unsafe.Pointer(&connections)); err != nil { //nolint:gosec // Windows NLM COM ABI, synchronous call with live storage
		return false, err
	}
	defer connections.Release()
	matched := false
	for {
		connection, err := nextNLM(connections)
		if err != nil || connection == nil {
			return matched, err
		}
		var id win.GUID
		err = nlmCall(connection, nlmGetAdapterID, unsafe.Pointer(&id)) //nolint:gosec // Windows NLM COM ABI, synchronous call with live storage
		connection.Release()
		if err != nil || id != adapter {
			return false, err
		}
		matched = true
	}
}

func networkProfileName(network *ole.IUnknown) (string, error) {
	var name *int16
	if err := nlmCall(network, nlmGetName, unsafe.Pointer(&name)); err != nil { //nolint:gosec // Windows NLM COM ABI, synchronous call with live storage
		return "", err
	}
	defer func() { _ = ole.SysFreeString(name) }()
	return ole.BstrToString((*uint16)(unsafe.Pointer(name))), nil //nolint:gosec // Windows NLM COM ABI, synchronous call with live storage
}

func nextNLM(enum *ole.IUnknown) (*ole.IUnknown, error) {
	var item *ole.IUnknown
	hr, _, _ := syscall.SyscallN(nlmMethod(enum, nlmNext), uintptr(unsafe.Pointer(enum)), 1, uintptr(unsafe.Pointer(&item)), 0) //nolint:gosec // Windows NLM COM ABI, synchronous call with live storage
	if hr != 0 && hr != 1 {                                                                                                     // S_FALSE: end of enumeration
		return nil, ole.NewError(hr)
	}
	return item, nil
}

func nlmMethod(obj *ole.IUnknown, slot int) uintptr {
	return *(*uintptr)(unsafe.Add(unsafe.Pointer(obj.VTable()), uintptr(slot)*unsafe.Sizeof(uintptr(0)))) //nolint:gosec // COM interface vtable
}

func nlmCall(obj *ole.IUnknown, slot int, arg unsafe.Pointer) error {
	hr, _, _ := syscall.SyscallN(nlmMethod(obj, slot), uintptr(unsafe.Pointer(obj)), uintptr(arg)) //nolint:gosec // Windows NLM COM ABI, synchronous call with live storage
	if hr != 0 {
		return fmt.Errorf("network list manager: %w", ole.NewError(hr))
	}
	return nil
}
