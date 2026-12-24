//go:build (linux && !android) || darwin

package main

import (
	"errors"
	"image"

	qr "github.com/piglig/go-qr"
)

var errQRSize = errors.New("the code does not fit")

// Version 40-M fits at most 2331 bytes. Bound input before the encoder
// allocates bit buffers, and render whole modules with a four-module margin.
func shareImage(uri string, side int) (*image.RGBA, error) {
	if uri == "" || len(uri) > 2331 {
		return nil, errQRSize
	}
	code, err := qr.EncodeBinary([]byte(uri), qr.Medium)
	if err != nil {
		return nil, err
	}
	scale := side / (code.Size() + 8)
	if scale < 2 {
		return nil, errQRSize
	}
	return code.ToImage(qr.NewQrCodeImgConfig(scale, 4))
}
