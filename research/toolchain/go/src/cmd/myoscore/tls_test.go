// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package myoscore

import (
	"testing"
	"unsafe"
)

// tlsProbeBuf is the patch target for TestPatchTLS. It is a package-level
// buffer (not a local slice) because the patch site is passed as a uintptr,
// exactly like the module mapping in the loader; the compiler must not assume
// the buffer is unchanged across the call.
var tlsProbeBuf [32]byte

// TestPatchTLS checks the crossos TLS placeholder rewrite: the compiler emits
// MOVQ (TLS), r followed by a MOVL $0, r filler (5 bytes for AX..DI, 6 for
// R8..R15); the loader overwrites the whole slot with the running host's
// g-from-TLS sequence.
func TestPatchTLS(t *testing.T) {
	reset := func(reg int) {
		for i := range tlsProbeBuf {
			tlsProbeBuf[i] = 0
		}
		b := tlsProbeBuf[:]
		// MOVQ (TLS), r: 64 <rex> 8b <modrm> 25 <disp32>
		b[0] = 0x64
		b[1] = 0x48 | byte((reg>>3)<<2)
		b[2] = 0x8b
		b[3] = 0x04 | byte((reg&7)<<3)
		b[4] = 0x25
		// filler: 41 BE imm32 for R8..R15, B8+rd imm32 for AX..DI
		if reg >= 8 {
			b[9] = 0x41
			b[10] = 0xbe
		} else {
			b[9] = byte(0xb8 + reg)
		}
	}
	slotOf := func(reg int) int {
		if reg >= 8 {
			return 15
		}
		return 14
	}
	// Linux: MOVQ FS:-8, reg (9 bytes) + NOPs
	for _, reg := range []int{0, 14} {
		reset(reg)
		st := &RelocState{HostOS: "linux", Crossos: true}
		st.patchTLS(uintptr(unsafe.Pointer(&tlsProbeBuf[5])))
		b := tlsProbeBuf[:]
		want := []byte{0x64, 0x48 | byte((reg>>3)<<2), 0x8b, 0x04 | byte((reg&7)<<3), 0x25, 0xf8, 0xff, 0xff, 0xff}
		for i, w := range want {
			if b[i] != w {
				t.Fatalf("linux reg %d byte %d = %#x want %#x", reg, i, b[i], w)
			}
		}
		for i := len(want); i < slotOf(reg); i++ {
			if b[i] != 0x90 {
				t.Fatalf("linux reg %d pad byte %d = %#x want NOP", reg, i, b[i])
			}
		}
	}
	// Darwin: MOVQ GS:0x30, reg
	{
		reset(14)
		st := &RelocState{HostOS: "darwin", Crossos: true}
		st.patchTLS(uintptr(unsafe.Pointer(&tlsProbeBuf[5])))
		b := tlsProbeBuf[:]
		if b[0] != 0x65 || b[5] != 0x30 || b[6] != 0 || b[7] != 0 || b[8] != 0 {
			t.Fatalf("darwin sequence wrong: % x", b[:9])
		}
	}
	// Windows: MOVQ runtime.tls_g(IP), reg; MOVQ GS:0(reg), reg; MOVQ 0(reg), reg
	{
		reset(14)
		st := &RelocState{HostOS: "windows", Crossos: true, Exports: map[string]HostExport{"runtime.tls_g": {Addr: 0x1000}}}
		st.patchTLS(uintptr(unsafe.Pointer(&tlsProbeBuf[5])))
		b := tlsProbeBuf[:]
		want := []byte{0x4c, 0x8b, 0x35, 0, 0, 0, 0, 0x65, 0x4d, 0x8b, 0x36, 0x4d, 0x8b, 0x36, 0x90}
		disp := *(*int32)(unsafe.Pointer(&b[3]))
		wantDisp := int32(int64(0x1000) - int64(uintptr(unsafe.Pointer(&tlsProbeBuf[0]))+7))
		if disp != wantDisp {
			t.Fatalf("windows tls_g disp = %d want %d", disp, wantDisp)
		}
		for i := range want {
			if i == 3 || i == 4 || i == 5 || i == 6 {
				continue
			}
			if b[i] != want[i] {
				t.Fatalf("windows byte %d = %#x want %#x", i, b[i], want[i])
			}
		}
	}
	// Native image: only the 9-byte instruction is patched; the filler of the
	// following instruction must not be touched.
	{
		reset(14)
		st := &RelocState{HostOS: "linux", Crossos: false}
		st.patchTLS(uintptr(unsafe.Pointer(&tlsProbeBuf[5])))
		b := tlsProbeBuf[:]
		if b[9] != 0x41 || b[10] != 0xbe {
			t.Fatalf("native patch overwrote the next instruction: % x", b[:12])
		}
	}
}
