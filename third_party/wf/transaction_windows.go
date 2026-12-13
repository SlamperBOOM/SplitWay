// Splitway addition to the local wf fork.
package wf

import (
	"errors"
	"syscall"

	"golang.org/x/sys/windows"
)

var (
	fwpm              = windows.NewLazySystemDLL("fwpuclnt.dll")
	beginTransaction  = fwpm.NewProc("FwpmTransactionBegin0")
	commitTransaction = fwpm.NewProc("FwpmTransactionCommit0")
	abortTransaction  = fwpm.NewProc("FwpmTransactionAbort0")
)

// Transaction commits all changes to this session or discards them together.
// WFP returns a DWORD status directly, not via GetLastError.
func (s *Session) Transaction(update func() error) (err error) {
	if status, _, _ := beginTransaction.Call(uintptr(s.handle), 0); status != 0 {
		return syscall.Errno(status)
	}
	committed := false
	defer func() {
		if !committed {
			if status, _, _ := abortTransaction.Call(uintptr(s.handle)); status != 0 {
				err = errors.Join(err, syscall.Errno(status))
			}
		}
	}()
	if err = update(); err != nil {
		return err
	}
	if status, _, _ := commitTransaction.Call(uintptr(s.handle)); status != 0 {
		return syscall.Errno(status)
	}
	committed = true
	return nil
}
