package main

import (
	"testing"
	"time"
)

func TestQRLayout(t *testing.T) {
	// Available client pixels exclude the taskbar and native window frame.
	for _, tc := range []struct {
		width, height, dpi int32
	}{
		{704, 513, 96}, {1040, 770, 144}, {1408, 1026, 192},
		{704, 513, 192}, {1904, 993, 96}, {2560, 1360, 240},
	} {
		layout := layoutQR(tc.width, tc.height, tc.dpi)
		if layout.maxSide < 185 || layout.width > tc.width || layout.height(layout.maxSide) > tc.height ||
			layout.maxSide+2*layout.gap > layout.width || layout.header < 2*layout.bodySize ||
			layout.footer < 5*layout.bodySize {
			t.Errorf("layout %+v does not fit %+v", layout, tc)
		}
		if tc.dpi == 96 && layout.maxSide < 370 {
			t.Error("version 40 should fit at two pixels per module")
		}
	}
	if layoutQR(0, 700, 96).maxSide != 0 || layoutQR(720, 20, 96).maxSide != 0 {
		t.Fatal("invalid work area accepted")
	}
	if layoutQR(1600, 1200, 192).bodySize != 2*layoutQR(800, 600, 96).bodySize {
		t.Error("font does not follow the screen scale")
	}
}

func TestQRSeconds(t *testing.T) {
	for _, tc := range []struct {
		left time.Duration
		want int32
	}{
		{time.Minute, 60}, {time.Minute - time.Millisecond, 60},
		{59 * time.Second, 59}, {time.Millisecond, 1}, {0, 0}, {-time.Second, 0},
	} {
		if n := qrSeconds(tc.left); n != tc.want {
			t.Errorf("for %v got %d, want %d", tc.left, n, tc.want)
		}
	}
}
