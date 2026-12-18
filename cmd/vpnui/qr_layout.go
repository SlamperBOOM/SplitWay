package main

import "time"

// All measurements are client pixels. Only the surrounding UI scales with
// DPI. The encoder chooses a whole number of pixels per QR module.
type qrLayout struct {
	width, header, footer, gap int32
	inset, bodySize, titleSize int32
	maxSide                    int32
}

func layoutQR(width, height, dpi int32) qrLayout {
	if width < 360 || height < 300 {
		return qrLayout{}
	}
	// On a small screen at high zoom keep space for the full warning and QR.
	dpi = max(96, min(dpi, 384, width*96/400, height*96/320))
	px := func(n int32) int32 { return (n*dpi + 48) / 96 }
	l := qrLayout{
		width: min(width, px(440)), header: px(52), footer: px(80), gap: px(18),
		inset: px(20), bodySize: px(14), titleSize: px(16),
	}
	if height < px(560) {
		l.header, l.footer, l.gap = px(42), px(72), px(12)
	}
	l.maxSide = min(l.width-2*l.inset, height-l.height(0))
	return l
}

func (l qrLayout) height(side int32) int32 { return l.header + 2*l.gap + side + l.footer }

func qrSeconds(left time.Duration) int32 {
	left = max(0, min(left, time.Minute))
	return int32((left + time.Second - 1) / time.Second)
}
