package main

import (
	"testing"

	"github.com/wailsapp/wails/v3/pkg/w32"
)

func TestQRWindowLifetime(t *testing.T) {
	for _, tc := range []struct {
		name    string
		msg     uint32
		wp      uintptr
		expired bool
		close   bool
	}{
		{"deactivate", w32.WM_ACTIVATE, w32.WA_INACTIVE, false, false},
		{"lose keyboard focus", w32.WM_KILLFOCUS, 0, false, false},
		{"countdown continues", w32.WM_TIMER, 2, false, false},
		{"reactivate", w32.WM_ACTIVATE, w32.WA_ACTIVE, false, false},
		{"other key", w32.WM_KEYDOWN, w32.VK_RETURN, false, false},
		{"escape", w32.WM_KEYDOWN, w32.VK_ESCAPE, false, true},
		{"close button", w32.WM_CLOSE, 0, false, true},
		{"timeout in background", w32.WM_TIMER, 1, false, true},
		{"deadline while inactive", w32.WM_PAINT, 0, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := dismissQR(tc.msg, tc.wp, tc.expired); got != tc.close {
				t.Errorf("close = %v, want %v", got, tc.close)
			}
		})
	}
}
