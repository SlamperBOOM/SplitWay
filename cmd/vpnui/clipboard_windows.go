package main

import (
	"runtime"
	"slices"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/w32"
	win "golang.org/x/sys/windows"
)

var (
	clipUser     = win.NewLazySystemDLL("user32.dll")
	clipKernel   = win.NewLazySystemDLL("kernel32.dll")
	clipRegister = clipUser.NewProc("RegisterClipboardFormatW")
	clipSequence = clipUser.NewProc("GetClipboardSequenceNumber")
	clipAlloc    = clipKernel.NewProc("GlobalAlloc")
	clipFree     = clipKernel.NewProc("GlobalFree")
	clipSize     = clipKernel.NewProc("GlobalSize")
	clipLock     = clipKernel.NewProc("GlobalLock")
	clipUnlock   = clipKernel.NewProc("GlobalUnlock")
	clipCopy     = clipKernel.NewProc("RtlMoveMemory")
)

const (
	// A restarted GUI has no saved sequence number. Keep the marker as well.
	sharedURIFormat = "SplitWay.SharedURI"
	// Windows excludes the whole item from clipboard history and cloud sync.
	excludeClipboardFormat = "ExcludeClipboardContentFromMonitorProcessing"
)

func registerClipboardFormat(format string) uint {
	name, _ := win.UTF16PtrFromString(format)
	id, _, _ := clipRegister.Call(uintptr(unsafe.Pointer(name))) //nolint:gosec // Win32 string argument
	return uint(id)
}

func sharedSequence() uint32 {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	format := registerClipboardFormat(sharedURIFormat)
	if format == 0 || !w32.OpenClipboard(0) {
		return 0
	}
	defer w32.CloseClipboard()
	if !w32.IsClipboardFormatAvailable(format) {
		return 0
	}
	seq, _, _ := clipSequence.Call()
	return uint32(seq) //nolint:gosec // GetClipboardSequenceNumber returns DWORD
}

// Inspect the marker and read external text under a single OpenClipboard.
// Closing and reopening in between could let the helper replace the text.
func readImportClipboard(saved uint32) string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	format := registerClipboardFormat(sharedURIFormat)
	if format == 0 || !w32.OpenClipboard(0) {
		return ""
	}
	defer w32.CloseClipboard()
	seq, _, _ := clipSequence.Call()
	if !canImportClipboard(saved, uint32(seq), w32.IsClipboardFormatAvailable(format)) { //nolint:gosec // DWORD
		return ""
	}
	h := w32.GetClipboardData(w32.CF_UNICODETEXT)
	if h == 0 {
		return ""
	}
	n, _, _ := clipSize.Call(h)
	if n < 2 {
		return ""
	}
	ptr, _, _ := clipLock.Call(h)
	if ptr == 0 {
		return ""
	}
	defer func() { _, _, _ = clipUnlock.Call(h) }()
	buf := make([]uint16, min(n/2, maxClipboardText+1))
	defer clear(buf)
	_, _, _ = clipCopy.Call(uintptr(unsafe.Pointer(&buf[0])), ptr, uintptr(len(buf)*2)) //nolint:gosec // bounded by GlobalSize
	if !slices.Contains(buf, 0) {
		return ""
	}
	return win.UTF16ToString(buf)
}

// Prepare movable memory before EmptyClipboard. A successful SetClipboardData
// transfers ownership to Windows. On failure the helper must release it.
func clipboardBlock(data []uint16) uintptr {
	n := uintptr(len(data) * 2)
	h, _, _ := clipAlloc.Call(w32.GHND, n)
	if h == 0 {
		return 0
	}
	ptr, _, _ := clipLock.Call(h)
	if ptr == 0 {
		_, _, _ = clipFree.Call(h)
		return 0
	}
	_, _, _ = clipCopy.Call(ptr, uintptr(unsafe.Pointer(&data[0])), n) //nolint:gosec // Win32 buffer of n bytes
	_, _, _ = clipUnlock.Call(h)
	return h
}

type sharedClipboardBlocks struct {
	exclusion, marker, text uintptr
}

// Never expose the URI unless Windows accepted both formats in the same
// open clipboard. Zero each transferred handle so only our blocks are freed.
func (b *sharedClipboardBlocks) publish(exclude, marker uint, set func(uint, uintptr) uintptr) bool {
	if set(exclude, b.exclusion) == 0 {
		return false
	}
	b.exclusion = 0
	if set(marker, b.marker) == 0 {
		return false
	}
	b.marker = 0
	if set(w32.CF_UNICODETEXT, b.text) == 0 {
		return false
	}
	b.text = 0
	return true
}

func writeSharedClipboard(uri string) (written bool) {
	data, err := win.UTF16FromString(uri)
	if err != nil || uri == "" {
		return false
	}
	defer clear(data)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	format := registerClipboardFormat(sharedURIFormat)
	exclude := registerClipboardFormat(excludeClipboardFormat)
	if format == 0 || exclude == 0 {
		return false
	}
	// EmptyClipboard needs an actual owner for subsequent SetClipboardData.
	class, _ := win.UTF16PtrFromString("STATIC")
	owner := w32.CreateWindowEx(0, class, nil, w32.WS_POPUP, 0, 0, 0, 0, 0, 0, w32.GetModuleHandle(""), nil)
	if owner == 0 {
		return false
	}
	defer w32.DestroyWindow(owner)
	blocks := sharedClipboardBlocks{
		exclusion: clipboardBlock([]uint16{1, 0}),
		marker:    clipboardBlock([]uint16{1, 0}),
		text:      clipboardBlock(data),
	}
	defer func() {
		for _, h := range [...]uintptr{blocks.exclusion, blocks.marker, blocks.text} {
			if h != 0 {
				_, _, _ = clipFree.Call(h)
			}
		}
	}()
	if blocks.exclusion == 0 || blocks.marker == 0 || blocks.text == 0 || !w32.OpenClipboard(owner) {
		return false
	}
	defer func() {
		if !w32.CloseClipboard() {
			written = false
		}
	}()
	return w32.EmptyClipboard() && blocks.publish(exclude, format, w32.SetClipboardData)
}
