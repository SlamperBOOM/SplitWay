package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"strings"
	"testing"
)

// dib packs img as a clipboard DIB: a BITMAPV5HEADER with BI_BITFIELDS (32 bit) or a
// BITMAPINFOHEADER with BI_RGB (24 bit, rows padded to 4 bytes). topDown stores the first row
// first (negative height).
func dib(img image.Image, bits int, v5, topDown bool) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	stride := (w*bits + 31) / 32 * 4
	var buf bytes.Buffer
	le := func(v any) { _ = binary.Write(&buf, binary.LittleEndian, v) }
	size, comp := uint32(40), uint32(0)
	if v5 {
		size, comp = 124, 3
	}
	height := int32(h)
	if topDown {
		height = -height
	}
	le(size)
	le(int32(w))
	le(height)
	le(uint16(1))
	le(uint16(bits))
	le(comp)
	le(uint32(stride * h))
	le([4]uint32{}) // resolution, colours used, colours important
	if v5 {
		le([4]uint32{0x00ff0000, 0x0000ff00, 0x000000ff, 0xff000000}) // R, G, B, A masks
		buf.Write(make([]byte, 124-56))
	}
	row := make([]byte, stride)
	for i := 0; i < h; i++ {
		y := h - 1 - i
		if topDown {
			y = i
		}
		for x := 0; x < w; x++ {
			r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			p := row[x*bits/8:]
			p[0], p[1], p[2] = byte(bl>>8), byte(g>>8), byte(r>>8)
			if bits == 32 {
				p[3] = 0xff
			}
		}
		buf.Write(row)
	}
	return buf.Bytes()
}

func TestImageFromDIB(t *testing.T) {
	pic := qrPicture(t, qrLink, 301, 333, 317) // odd width: 24-bit rows need padding
	for _, c := range []struct {
		name        string
		bits        int
		v5, topDown bool
	}{
		{"V5 32-bit bitfields", 32, true, false},
		{"info 24-bit bottom-up", 24, false, false},
		{"info 24-bit top-down", 24, false, true},
		{"V5 32-bit top-down", 32, true, true},
	} {
		img, err := imageFromDIB(dib(pic, c.bits, c.v5, c.topDown))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if img.Bounds().Dx() != 333 || img.Bounds().Dy() != 317 {
			t.Errorf("%s: size %v", c.name, img.Bounds())
		}
		if got, err := decodeQR(img); err != nil || got != qrLink {
			t.Errorf("%s: %q, %v", c.name, got, err)
		}
	}
}

func TestImageFromDIBBad(t *testing.T) {
	good := dib(qrPicture(t, qrLink, 200, 200, 200), 24, false, false)
	eightBit := bytes.Clone(good)
	binary.LittleEndian.PutUint16(eightBit[14:], 8)
	huge := bytes.Clone(good)
	binary.LittleEndian.PutUint32(huge[4:], 1<<20)
	binary.LittleEndian.PutUint32(huge[8:], 1<<20)
	for name, b := range map[string][]byte{
		"empty":          nil,
		"short header":   good[:20],
		"truncated bits": good[:len(good)-10],
		"8-bit":          eightBit,
		"huge":           huge,
		"over 10 MB":     append(bytes.Clone(good), make([]byte, maxImageBytes)...),
	} {
		if _, err := imageFromDIB(b); err == nil {
			t.Errorf("%s: no error", name)
		} else if name == "over 10 MB" && !strings.HasPrefix(err.Error(), "IMAGE_TOO_LARGE") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
