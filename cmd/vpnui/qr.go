package main

import (
	"errors"
	"image"
	_ "image/jpeg" // decoders for image.Decode
	_ "image/png"
	"os"
	"path/filepath"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"

	"customvpnclient/internal/profile"
)

// maxImageBytes caps a QR picture, from a file or the clipboard (FR-007).
const maxImageBytes = 10 << 20

// maxImagePixels caps the decoded size: a small compressed file can expand to gigabytes.
const maxImagePixels = 50_000_000

// The "CODE: " prefixes let the window show these in its language (frontend/src/i18n.ts).
var (
	errNoQR       = errors.New("QR_NOT_FOUND: No QR code found in the picture")
	errTooLarge   = errors.New("IMAGE_TOO_LARGE: The picture is larger than 10 MB")
	errUnreadable = errors.New("IMAGE_UNREADABLE: The file is not a PNG or JPEG picture")
)

// decodeQRFile returns the text of the QR code in a PNG or JPEG file.
func decodeQRFile(path string) (string, error) {
	f, err := os.Open(path) // #nosec G304 -- a file the user picked, read with the user's rights
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if fi.Size() > maxImageBytes {
		return "", errTooLarge
	}
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return "", errUnreadable
	}
	if cfg.Width*cfg.Height > maxImagePixels {
		return "", errTooLarge
	}
	if _, err := f.Seek(0, 0); err != nil {
		return "", err
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return "", errUnreadable
	}
	return decodeQR(img)
}

// decodeQR returns the text of the QR code in img.
func decodeQR(img image.Image) (string, error) {
	bmp, err := gozxing.NewBinaryBitmapFromImage(img)
	if err != nil {
		return "", errNoQR
	}
	res, err := qrcode.NewQRCodeReader().Decode(bmp, map[gozxing.DecodeHintType]any{gozxing.DecodeHintType_TRY_HARDER: true})
	if err != nil {
		return "", errNoQR
	}
	return res.GetText(), nil
}

// ImportQR lets the user pick a picture with a QR code and imports its text like pasted text.
// An empty profile means the user cancelled.
func (v *VPN) ImportQR() (profile.Profile, error) {
	l := v.lang()
	path, err := v.app.Dialog.OpenFile().SetTitle(tr(l, "dialog.qrImage")).CanChooseFiles(true).
		AddFilter(tr(l, "dialog.pictures"), "*.png;*.jpg;*.jpeg").PromptForSingleSelection()
	if err != nil || path == "" {
		return profile.Profile{}, err
	}
	text, err := decodeQRFile(path)
	if err != nil {
		return profile.Profile{}, err
	}
	return v.ImportProfile(text, filepath.Base(path))
}
