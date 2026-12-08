package windows

import (
	"errors"
	"fmt"
	"strings"
	"unsafe"

	win "golang.org/x/sys/windows"
)

// KillByPath terminates every process whose image is exactly path (case-insensitive) and
// waits for it to exit before returning. Recovery uses it for engine processes a crashed service left
// running (FR-018): matching the full path never touches another program's copy.
func KillByPath(path string) (int, error) {
	snap, err := win.CreateToolhelp32Snapshot(win.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, err
	}
	defer win.CloseHandle(snap) //nolint:errcheck
	var e win.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e)) // #nosec G103 -- required by the Win32 API
	killed := 0
	var errs []error
	for err = win.Process32First(snap, &e); err == nil; err = win.Process32Next(snap, &e) {
		if img := imagePath(e.ProcessID); img == "" || !strings.EqualFold(img, path) {
			continue
		}
		h, err := win.OpenProcess(win.PROCESS_TERMINATE|win.SYNCHRONIZE, false, e.ProcessID)
		if err != nil {
			if !errors.Is(err, win.ERROR_INVALID_PARAMETER) { // the process may have just exited
				errs = append(errs, err)
			}
			continue
		}
		if err := win.TerminateProcess(h, 1); err != nil {
			if status, _ := win.WaitForSingleObject(h, 0); status != win.WAIT_OBJECT_0 {
				errs = append(errs, err)
			}
		} else if status, err := win.WaitForSingleObject(h, 5000); err != nil {
			errs = append(errs, err)
		} else if status != win.WAIT_OBJECT_0 {
			errs = append(errs, fmt.Errorf("process %d did not exit after termination (wait status %d)", e.ProcessID, status))
		} else {
			killed++
		}
		_ = win.CloseHandle(h)
	}
	return killed, errors.Join(errs...)
}

func imagePath(pid uint32) string {
	h, err := win.OpenProcess(win.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer win.CloseHandle(h) //nolint:errcheck
	var buf [win.MAX_LONG_PATH]uint16
	n := uint32(win.MAX_LONG_PATH)
	if win.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return ""
	}
	return win.UTF16ToString(buf[:n])
}
