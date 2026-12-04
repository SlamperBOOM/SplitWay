// Copyright (c) 2021 The Inet.Af AUTHORS. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package wf

import "testing"

// Structs with pointers must never land on an unaligned address: the Go runtime throws
// "bulkBarrierPreWrite: unaligned arguments" when a write barrier is active (CustomVPNClient
// lab crash, 2026-12-02).
func TestArenaAllocAligned(t *testing.T) {
	var a arena
	defer a.Dispose()
	for _, n := range []uintptr{3, 7, 1, 16, 2, 9} {
		if p := uintptr(a.Alloc(n)); p%8 != 0 {
			t.Fatalf("Alloc(%d) after odd sizes returned %#x, not 8-byte aligned", n, p)
		}
	}
}
