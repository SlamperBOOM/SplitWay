package windows

import (
	"strings"
	"unsafe"

	win "golang.org/x/sys/windows"
)

// KillByPath terminates every process whose image is exactly path (case-insensitive) and
// returns how many it killed. Recovery uses it for engine processes a crashed service left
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
	for err = win.Process32First(snap, &e); err == nil; err = win.Process32Next(snap, &e) {
		if img := imagePath(e.ProcessID); img == "" || !strings.EqualFold(img, path) {
			continue
		}
		h, err := win.OpenProcess(win.PROCESS_TERMINATE, false, e.ProcessID)
		if err != nil {
			continue
		}
		if win.TerminateProcess(h, 1) == nil {
			killed++
		}
		_ = win.CloseHandle(h)
	}
	return killed, nil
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
