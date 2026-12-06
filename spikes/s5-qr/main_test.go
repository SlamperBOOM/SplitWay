// Package s5qr is spike S-5 (feature 003 T001): can github.com/makiuchi-d/gozxing decode a QR
// code from a 12-megapixel phone-style JPEG in under 2 s? Run: go test ./spikes/s5-qr -v
package s5qr

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"strings"
	"testing"
	"time"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

// A fake AmneziaWG config of typical size (documentation address, fake keys).
var profile = "[Interface]\nPrivateKey = " + strings.Repeat("A", 43) + "=\nAddress = 10.8.0.2/32\nDNS = 1.1.1.1\nJc = 4\nJmin = 40\nJmax = 70\nS1 = 0\nS2 = 0\nH1 = 1\nH2 = 2\nH3 = 3\nH4 = 4\n\n[Peer]\nPublicKey = " + strings.Repeat("B", 43) + "=\nPresharedKey = " + strings.Repeat("C", 43) + "=\nAllowedIPs = 0.0.0.0/0, ::/0\nEndpoint = 203.0.113.10:51820\nPersistentKeepalive = 25\n"

func TestDecode12MPJPEG(t *testing.T) {
	m, err := qrcode.NewQRCodeWriter().Encode(profile, gozxing.BarcodeFormat_QR_CODE, 1200, 1200, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The code fills a third of a 4000x3000 photo, slightly grey like a screen shot from a phone.
	photo := image.NewRGBA(image.Rect(0, 0, 4000, 3000))
	draw.Draw(photo, photo.Bounds(), &image.Uniform{color.RGBA{230, 230, 225, 255}}, image.Point{}, draw.Src)
	draw.Draw(photo, image.Rect(1400, 900, 2600, 2100), m, image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, photo, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	t.Logf("JPEG %d bytes, text %d bytes", buf.Len(), len(profile))

	start := time.Now()
	img, err := jpeg.Decode(&buf)
	if err != nil {
		t.Fatal(err)
	}
	bmp, err := gozxing.NewBinaryBitmapFromImage(img)
	if err != nil {
		t.Fatal(err)
	}
	res, err := qrcode.NewQRCodeReader().Decode(bmp, map[gozxing.DecodeHintType]interface{}{gozxing.DecodeHintType_TRY_HARDER: true})
	took := time.Since(start)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if res.GetText() != profile {
		t.Fatalf("decoded text differs")
	}
	t.Logf("JPEG decode + QR decode took %v", took)
	if took > 2*time.Second {
		t.Fatalf("took %v, want under 2 s (SC-002)", took)
	}
}
