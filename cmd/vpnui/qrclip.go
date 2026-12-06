package main

import (
	"encoding/binary"
	"errors"
	"image"
	"math/bits"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"customvpnclient/internal/profile"
)

var errNoPicture = errors.New("NO_PICTURE: There is no picture on the clipboard")

// imageFromDIB reads a packed DIB as Windows puts it on the clipboard (CF_DIB, CF_DIBV5):
// a BITMAPINFOHEADER, V4 or V5 header, the colour masks of a 40-byte BI_BITFIELDS header, then
// the rows, bottom-up unless the height is negative. 24- and 32-bit only: screenshots and
// copied pictures are one of those. Returns a grey picture, all a QR decoder needs.
func imageFromDIB(b []byte) (image.Image, error) {
	if len(b) > maxImageBytes {
		return nil, errTooLarge
	}
	bad := errors.New("IMAGE_UNREADABLE: The clipboard picture is not in a supported format")
	if len(b) < 40 {
		return nil, bad
	}
	le := binary.LittleEndian
	size := le.Uint32(b[0:])
	w, h := int64(int32(le.Uint32(b[4:]))), int64(int32(le.Uint32(b[8:]))) // #nosec G115 -- the header fields are signed; a negative height means top-down rows
	bpp, comp := le.Uint16(b[14:]), le.Uint32(b[16:])
	clrUsed := le.Uint32(b[32:])
	topDown := h < 0
	if topDown {
		h = -h
	}
	if size < 40 || uint64(size) > uint64(len(b)) || w <= 0 || h <= 0 || w*h > maxImagePixels || (bpp != 24 && bpp != 32) {
		return nil, bad
	}
	masks := [3]uint32{0x00ff0000, 0x0000ff00, 0x000000ff} // R, G, B
	off := int64(size)
	switch comp {
	case 0: // BI_RGB
	case 3, 6: // BI_BITFIELDS, BI_ALPHABITFIELDS
		if bpp != 32 {
			return nil, bad
		}
		at := int64(40)
		if size == 40 { // the masks follow the header
			at = off
			off += 12
			if comp == 6 {
				off += 4
			}
		}
		if at+12 > int64(len(b)) {
			return nil, bad
		}
		for i := range masks {
			masks[i] = le.Uint32(b[at+int64(i)*4:])
		}
	default:
		return nil, bad
	}
	off += int64(clrUsed) * 4
	stride := (w*int64(bpp) + 31) / 32 * 4
	if off+stride*h > int64(len(b)) {
		return nil, bad
	}
	var shift, maxv [3]uint32
	for i, m := range masks {
		if m == 0 {
			return nil, bad
		}
		shift[i] = uint32(bits.TrailingZeros32(m)) // #nosec G115 -- 0..32
		maxv[i] = m >> shift[i]
	}
	img := image.NewGray(image.Rect(0, 0, int(w), int(h)))
	n := int64(bpp / 8)
	for y := int64(0); y < h; y++ {
		src := y
		if !topDown {
			src = h - 1 - y
		}
		row := b[off+src*stride:]
		for x := int64(0); x < w; x++ {
			var px uint32
			if n == 4 {
				px = le.Uint32(row[x*4:])
			} else {
				px = uint32(row[x*3]) | uint32(row[x*3+1])<<8 | uint32(row[x*3+2])<<16
			}
			var c [3]uint32
			for i := range c {
				c[i] = (px & masks[i]) >> shift[i] * 255 / maxv[i]
			}
			img.Pix[y*int64(img.Stride)+x] = uint8((299*c[0] + 587*c[1] + 114*c[2]) / 1000) // #nosec G115 -- channels are 0..255, so is the weighted mean
		}
	}
	return img, nil
}

var (
	user32                     = windows.NewLazySystemDLL("user32.dll")
	kernel32                   = windows.NewLazySystemDLL("kernel32.dll")
	openClipboard              = user32.NewProc("OpenClipboard")
	closeClipboard             = user32.NewProc("CloseClipboard")
	getClipboardData           = user32.NewProc("GetClipboardData")
	isClipboardFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")
	globalLock                 = kernel32.NewProc("GlobalLock")
	globalUnlock               = kernel32.NewProc("GlobalUnlock")
	globalSize                 = kernel32.NewProc("GlobalSize")
)

const (
	cfDIB   = 8
	cfDIBV5 = 17
)

// clipboardDIB copies the clipboard picture (CF_DIBV5, else CF_DIB): the Wails clipboard API
// reads text only.
func clipboardDIB() ([]byte, error) {
	var ok uintptr
	for i := 0; i < 10; i++ { // another program may hold the clipboard for a moment
		if ok, _, _ = openClipboard.Call(0); ok != 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if ok == 0 {
		return nil, errors.New("CLIPBOARD_BUSY: The clipboard is in use by another program; try again")
	}
	defer func() { _, _, _ = closeClipboard.Call() }()
	format := uintptr(cfDIBV5)
	if r, _, _ := isClipboardFormatAvailable.Call(format); r == 0 {
		if format = cfDIB; func() bool { r, _, _ := isClipboardFormatAvailable.Call(format); return r == 0 }() {
			return nil, errNoPicture
		}
	}
	h, _, _ := getClipboardData.Call(format)
	if h == 0 {
		return nil, errNoPicture
	}
	n, _, _ := globalSize.Call(h)
	if n > maxImageBytes {
		return nil, errTooLarge
	}
	p, _, err := globalLock.Call(h)
	if p == 0 {
		return nil, err
	}
	defer func() { _, _, _ = globalUnlock.Call(h) }()
	// The clipboard owns the memory; copied while locked. p came from a syscall, so the
	// uintptr-to-pointer conversion is the documented pattern (vet cannot tell).
	return append([]byte(nil), unsafe.Slice(*(**byte)(unsafe.Pointer(&p)), n)...), nil // #nosec G103 -- GlobalLock memory of GlobalSize bytes, copied before unlock
}

// PasteQR imports the profile in the QR code of the clipboard picture (US4 scenario 5).
func (v *VPN) PasteQR() (profile.Profile, error) {
	b, err := clipboardDIB()
	if err != nil {
		return profile.Profile{}, err
	}
	img, err := imageFromDIB(b)
	if err != nil {
		return profile.Profile{}, err
	}
	text, err := decodeQR(img)
	if err != nil {
		return profile.Profile{}, err
	}
	return v.ImportProfile(text, "")
}
