package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

// Fake keys and a documentation address only.
var (
	qrAWG  = "[Interface]\nPrivateKey = " + strings.Repeat("A", 43) + "=\nAddress = 10.8.0.2/32\n\n[Peer]\nPublicKey = " + strings.Repeat("B", 43) + "=\nAllowedIPs = 0.0.0.0/0\nEndpoint = 203.0.113.10:51820\n"
	qrLink = fakeLink()
)

// fakeLink looks like an Amnezia link (base64 of compressed data), so varied. A short string
// repeated eight times did not decode with gozxing at any size; real links are not like that.
func fakeLink() string {
	var b []byte
	for s := sha256.Sum256([]byte("cvpn")); len(b) < 120; s = sha256.Sum256(s[:]) {
		b = append(b, s[:]...)
	}
	return "vpn://" + base64.RawURLEncoding.EncodeToString(b)
}

// qrPicture draws text as a QR code of side px in the middle of a w x h light-grey picture.
func qrPicture(t testing.TB, text string, px, w, h int) image.Image {
	t.Helper()
	m, err := qrcode.NewQRCodeWriter().Encode(text, gozxing.BarcodeFormat_QR_CODE, px, px, nil)
	if err != nil {
		t.Fatal(err)
	}
	pic := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(pic, pic.Bounds(), &image.Uniform{color.RGBA{230, 230, 225, 255}}, image.Point{}, draw.Src)
	at := image.Pt((w-px)/2, (h-px)/2)
	draw.Draw(pic, image.Rectangle{at, at.Add(image.Pt(px, px))}, m, image.Point{}, draw.Src)
	return pic
}

func writePicture(t testing.TB, name string, img image.Image) string {
	t.Helper()
	var buf bytes.Buffer
	var err error
	if strings.HasSuffix(name, ".png") {
		err = png.Encode(&buf, img)
	} else {
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85})
	}
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDecodeQRFile(t *testing.T) {
	for _, c := range []struct{ name, text string }{{"awg.png", qrAWG}, {"link.jpg", qrLink}, {"awg.jpg", qrAWG}} {
		got, err := decodeQRFile(writePicture(t, c.name, qrPicture(t, c.text, 500, 800, 700)))
		if err != nil || got != c.text {
			t.Errorf("%s: %q, %v", c.name, got, err)
		}
	}
	blank := image.NewRGBA(image.Rect(0, 0, 300, 300))
	draw.Draw(blank, blank.Bounds(), image.White, image.Point{}, draw.Src)
	if _, err := decodeQRFile(writePicture(t, "blank.png", blank)); err == nil || !strings.HasPrefix(err.Error(), "QR_NOT_FOUND") {
		t.Errorf("blank picture: %v", err)
	}
	if _, err := decodeQRFile(filepath.Join(t.TempDir(), "missing.png")); err == nil {
		t.Error("missing file decoded")
	}
	notImage := filepath.Join(t.TempDir(), "not.png")
	_ = os.WriteFile(notImage, []byte("[Interface]"), 0o600)
	if _, err := decodeQRFile(notImage); err == nil || !strings.HasPrefix(err.Error(), "IMAGE_UNREADABLE") {
		t.Errorf("not a picture: %v", err)
	}
}

func TestDecodeQRFileTooLarge(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxImageBytes + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	start := time.Now()
	if _, err := decodeQRFile(path); err == nil || !strings.HasPrefix(err.Error(), "IMAGE_TOO_LARGE") {
		t.Fatalf("over 10 MB: %v", err)
	}
	if time.Since(start) > 100*time.Millisecond {
		t.Error("refused only after reading the file")
	}
}

// SC-002: a 12-megapixel photo decodes in under 2 s.
func TestDecodeQR12MP(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	path := writePicture(t, "photo.jpg", qrPicture(t, qrAWG, 1200, 4000, 3000))
	start := time.Now()
	got, err := decodeQRFile(path)
	if err != nil || got != qrAWG {
		t.Fatalf("%q, %v", got, err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("took %v", took)
	}
}
