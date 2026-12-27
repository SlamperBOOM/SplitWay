package main

import (
	"slices"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/w32"
)

// No desktop or real clipboard required. Each successful SetClipboardData
// transfers exactly one block to Windows, even if a later call fails.
func TestSharedClipboardPublish(t *testing.T) {
	const exclude, marker = 0xc001, 0xc002
	for _, tc := range []struct {
		name      string
		failAt    uint
		wantCalls []uint
		owned     sharedClipboardBlocks
	}{
		{"exclusion refused", exclude, []uint{exclude}, sharedClipboardBlocks{1, 2, 3}},
		{"marker refused", marker, []uint{exclude, marker}, sharedClipboardBlocks{0, 2, 3}},
		{"text refused", w32.CF_UNICODETEXT, []uint{exclude, marker, w32.CF_UNICODETEXT}, sharedClipboardBlocks{0, 0, 3}},
		{"written", 0, []uint{exclude, marker, w32.CF_UNICODETEXT}, sharedClipboardBlocks{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := sharedClipboardBlocks{1, 2, 3}
			var calls []uint
			ok := b.publish(exclude, marker, func(format uint, block uintptr) uintptr {
				calls = append(calls, format)
				if block != uintptr(len(calls)) {
					t.Fatal("wrong block or data published out of order")
				}
				if format == tc.failAt {
					return 0
				}
				return block
			})
			if ok != (tc.failAt == 0) || !slices.Equal(calls, tc.wantCalls) || b != tc.owned {
				t.Fatalf("success=%t calls=%v remaining=%v", ok, calls, b)
			}
		})
	}
}
