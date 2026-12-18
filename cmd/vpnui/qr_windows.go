package main

import (
	"fmt"
	"image"
	"math"
	"runtime"
	"time"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
)

const qrStyle = w32.WS_CAPTION | w32.WS_SYSMENU

// The helper opens on the primary display. Reserve its taskbar and native frame.
func qrWorkArea() (w32.RECT, w32.RECT, qrLayout) {
	var monitor w32.MONITORINFO
	monitor.CbSize = uint32(unsafe.Sizeof(monitor))
	var frame w32.RECT
	if !w32.GetMonitorInfo(w32.MonitorFromWindow(0, w32.MONITOR_DEFAULTTOPRIMARY), &monitor) ||
		!w32.AdjustWindowRect(&frame, qrStyle, false) {
		return w32.RECT{}, w32.RECT{}, qrLayout{}
	}
	area := monitor.RcWork
	dpi := 96
	if dc := w32.GetDC(0); dc != 0 {
		dpi = min(384, max(96, w32.GetDeviceCaps(dc, w32.LOGPIXELSX)))
		w32.ReleaseDC(0, dc)
	}
	return area, frame, layoutQR(area.Right-area.Left-(frame.Right-frame.Left),
		area.Bottom-area.Top-(frame.Bottom-frame.Top), int32(dpi))
}

func qrAvailableSide() int {
	_, _, layout := qrWorkArea()
	return int(layout.maxSide)
}

// Match the light and dark sheet, ink, rule, switch and warning tokens in styles.css.
type qrPalette struct {
	sheet, ink, muted, rule, accent, warn, warnText w32.COLORREF
}

func qrColors(dark bool) qrPalette {
	if dark {
		return qrPalette{
			sheet: w32.RGB(26, 29, 33), ink: w32.RGB(232, 234, 229), muted: w32.RGB(169, 174, 167),
			rule: w32.RGB(46, 50, 56), accent: w32.RGB(255, 194, 61),
			warn: w32.RGB(58, 47, 16), warnText: w32.RGB(245, 214, 132),
		}
	}
	return qrPalette{
		sheet: w32.RGB(255, 255, 255), ink: w32.RGB(21, 23, 26), muted: w32.RGB(79, 84, 77),
		rule: w32.RGB(215, 217, 211), accent: w32.RGB(240, 180, 0),
		warn: w32.RGB(251, 239, 200), warnText: w32.RGB(87, 64, 0),
	}
}

func qrFont(size, weight int32) w32.HFONT {
	f := w32.LOGFONT{Height: -size, Weight: weight, CharSet: w32.DEFAULT_CHARSET, Quality: w32.CLEARTYPE_QUALITY}
	face, _ := windows.UTF16FromString("Segoe UI")
	copy(f.FaceName[:], face)
	return w32.CreateFontIndirect(&f)
}

type qrSheet struct {
	qrLayout
	colors           qrPalette
	title, body      w32.HFONT
	caption, warning []uint16
}

// Switching windows leaves the QR visible and does not restart its timer.
func dismissQR(msg uint32, wp uintptr, expired bool) bool {
	return expired || msg == w32.WM_CLOSE ||
		msg == w32.WM_KEYDOWN && wp == w32.VK_ESCAPE ||
		msg == w32.WM_TIMER && wp == 1
}

// The one-shot helper owns this window and its message loop on one OS thread.
func showQRWindow(img *image.RGBA, caption, warning string) bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// The callback outlives the window. Drop its reference to the pixels.
	defer func() { img = nil }()
	area, frame, layout := qrWorkArea()
	side := img.Bounds().Dx()
	if side <= 0 || side > math.MaxInt32 || side > int(layout.maxSide) || side != img.Bounds().Dy() || img.Stride != side*4 {
		return false
	}
	dark := w32.IsCurrentlyDarkMode()
	sheet := qrSheet{qrLayout: layout, colors: qrColors(dark)}
	var err error
	if sheet.caption, err = windows.UTF16FromString(caption); err != nil || caption == "" {
		return false
	}
	if sheet.warning, err = windows.UTF16FromString(warning); err != nil || warning == "" {
		return false
	}
	sheet.title = qrFont(layout.titleSize, w32.FW_SEMIBOLD)
	if sheet.title == 0 {
		return false
	}
	defer w32.DeleteObject(sheet.title)
	sheet.body = qrFont(layout.bodySize, w32.FW_NORMAL)
	if sheet.body == 0 {
		return false
	}
	defer w32.DeleteObject(sheet.body)
	width, height := int(area.Right-area.Left), int(area.Bottom-area.Top)
	outerWidth := int(layout.width + frame.Right - frame.Left)
	outerHeight := int(layout.height(int32(side)) + frame.Bottom - frame.Top)

	var shown, closing bool
	deadline := time.Now().Add(time.Minute)
	proc := func(hwnd w32.HWND, msg uint32, wp, lp uintptr) uintptr {
		if !closing && dismissQR(msg, wp, !time.Now().Before(deadline)) {
			closing = true
			clear(img.Pix)
			w32.ShowWindowAsync(hwnd, w32.SW_HIDE)
			w32.PostQuitMessage(0)
			return 0
		}
		if msg == w32.WM_TIMER && wp == 2 && !closing {
			// Repaint only the countdown strip. The image stays stationary.
			w32.InvalidateRect(hwnd, &w32.RECT{Right: layout.width, Bottom: layout.header}, false)
			return 0
		}
		if msg == w32.WM_PAINT && !closing {
			if !sheet.paint(hwnd, img, qrSeconds(time.Until(deadline))) {
				shown = false
				closing = true
				clear(img.Pix)
				w32.PostQuitMessage(0)
			} else {
				shown = true
			}
			return 0
		}
		return w32.DefWindowProc(hwnd, msg, wp, lp)
	}
	class, _ := windows.UTF16PtrFromString("SplitWay.ShareQR")
	title, _ := windows.UTF16PtrFromString("SplitWay · QR")
	wc := w32.WNDCLASSEX{
		Instance: w32.GetModuleHandle(""), ClassName: class, WndProc: windows.NewCallback(proc),
		Cursor: w32.LoadCursorWithResourceID(0, w32.IDC_ARROW),
	}
	wc.Icon = w32.LoadIconWithResourceID(wc.Instance, 3) // tools/mkicon
	wc.Size = uint32(unsafe.Sizeof(wc))
	if wc.Instance == 0 || w32.RegisterClassEx(&wc) == 0 {
		return false
	}
	hwnd := w32.CreateWindowEx(0, class, title, qrStyle, int(area.Left)+(width-outerWidth)/2,
		int(area.Top)+(height-outerHeight)/2, outerWidth, outerHeight, 0, 0, wc.Instance, nil)
	if hwnd == 0 {
		return false
	}
	defer w32.DestroyWindow(hwnd)
	w32.SetTheme(hwnd, dark)
	// Expiration is independent of the visual countdown.
	if w32.SetTimer(hwnd, 1, 60000, 0) == 0 {
		return false
	}
	defer w32.KillTimer(hwnd, 1)
	if w32.SetTimer(hwnd, 2, 1000, 0) == 0 {
		return false
	}
	defer w32.KillTimer(hwnd, 2)
	w32.ShowWindow(hwnd, w32.SW_SHOW)
	w32.SetForegroundWindow(hwnd)
	w32.SetFocus(hwnd)
	w32.UpdateWindow(hwnd)
	var m w32.MSG
	for {
		result := w32.GetMessage(&m, 0, 0, 0)
		if result <= 0 || result == 0xffffffff {
			return result == 0 && shown
		}
		w32.TranslateMessage(&m)
		w32.DispatchMessage(&m)
	}
}

func qrFill(dc w32.HDC, rect w32.RECT, color w32.COLORREF) bool {
	brush := w32.CreateSolidBrush(color)
	if brush == 0 {
		return false
	}
	defer w32.DeleteObject(brush)
	return w32.FillRect(dc, &rect, brush)
}

func (s qrSheet) paint(hwnd w32.HWND, img *image.RGBA, seconds int32) bool {
	var ps w32.PAINTSTRUCT
	dc := w32.BeginPaint(hwnd, &ps)
	if dc == 0 {
		return false
	}
	defer w32.EndPaint(hwnd, &ps)
	side := img.Bounds().Dx()
	if side <= 0 || side > math.MaxInt32 || side > int(s.maxSide) {
		return false
	}
	original := w32.SelectObject(dc, s.title)
	defer w32.SelectObject(dc, original)
	w32.SetBkMode(dc, w32.TRANSPARENT)
	c := s.colors
	band := w32.RECT{Top: s.header - max(2, s.titleSize/8), Right: s.width, Bottom: s.header}
	if !qrFill(dc, w32.RECT{Right: s.width, Bottom: band.Top}, c.sheet) || !qrFill(dc, band, c.rule) {
		return false
	}
	band.Right = s.width * seconds / 60
	if seconds > 0 && !qrFill(dc, band, c.accent) {
		return false
	}
	line := w32.RECT{Left: s.inset, Right: s.width - s.inset - 4*s.titleSize, Bottom: band.Top}
	const single = w32.DT_SINGLELINE | w32.DT_VCENTER | w32.DT_NOPREFIX
	w32.SetTextColor(dc, c.ink)
	if w32.DrawText(dc, s.caption, len(s.caption)-1, &line, single|w32.DT_END_ELLIPSIS) == 0 {
		return false
	}
	line.Left, line.Right = line.Right, s.width-s.inset
	countdown, _ := windows.UTF16FromString(fmt.Sprintf("%02d:%02d", seconds/60, seconds%60))
	w32.SetTextColor(dc, c.muted)
	if w32.DrawText(dc, countdown, len(countdown)-1, &line, single|w32.DT_RIGHT) == 0 {
		return false
	}
	if ps.RcPaint.Bottom <= s.header {
		return true
	}

	height := s.height(int32(side))
	footer := w32.RECT{Top: height - s.footer, Right: s.width, Bottom: height}
	if !qrFill(dc, w32.RECT{Top: s.header, Right: s.width, Bottom: footer.Top}, c.sheet) || !qrFill(dc, footer, c.warn) {
		return false
	}
	w32.SelectObject(dc, s.body)
	w32.SetTextColor(dc, c.warnText)
	footer.Left, footer.Right = s.inset, s.width-s.inset
	const wrapped = w32.DT_WORDBREAK | w32.DT_NOPREFIX
	measure := footer
	if w32.DrawText(dc, s.warning, len(s.warning)-1, &measure, wrapped|w32.DT_CALCRECT) == 0 ||
		measure.Bottom > footer.Bottom || measure.Right > footer.Right {
		return false
	}
	footer.Top += (footer.Bottom - measure.Bottom) / 2
	if w32.DrawText(dc, s.warning, len(s.warning)-1, &footer, wrapped) == 0 {
		return false
	}

	// Monochrome RGBA pixels are also BGRA. Negative height selects top-down
	// rows. GDI copies the pixels 1:1, including the white quiet zone.
	var bitmap w32.BITMAPINFO
	h := &bitmap.BmiHeader
	h.BiSize = uint32(unsafe.Sizeof(*h))
	h.BiWidth, h.BiHeight = int32(side), -int32(side)
	h.BiPlanes, h.BiBitCount = 1, 32
	x, y := (int(s.width)-side)/2, int(s.header+s.gap)
	if int(ps.RcPaint.Top) >= y+side || int(ps.RcPaint.Bottom) <= y ||
		int(ps.RcPaint.Left) >= x+side || int(ps.RcPaint.Right) <= x {
		return true
	}
	return w32.SetDIBitsToDevice(dc, x, y, side, side, 0, 0, 0, uint(side), img.Pix, &bitmap, w32.DIB_RGB_COLORS) > 0
}
