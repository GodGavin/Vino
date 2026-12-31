// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package myoscore

import (
	"encoding/binary"
)

// ReadString reads a little-endian length-prefixed string from b at *off.
func ReadString(b []byte, off *int) string {
	n := int(binary.LittleEndian.Uint32(b[*off:]))
	*off += 4
	s := string(b[*off : *off+n])
	*off += n
	return s
}

// GCSymbol is the minimal symbol information needed to build a conservative
// module data GC mask.
type GCSymbol struct {
	Section uint32
	Offset  uint64
	Size    uint64
	Kind    uint32
}

var gcDummyByte byte

// BuildDataGCMask builds the conservative GC bitmask for module data symbols
// of kind 7 (SDATA) or 9 (SBSS). The returned mask slice must be kept alive by
// the caller.
func BuildDataGCMask(syms []GCSymbol, dataLen int) (int32, *uint8, []byte) {
	nbits := dataLen / 8
	if nbits == 0 {
		return 0, &gcDummyByte, nil
	}
	mask := make([]byte, (nbits+7)/8)
	for _, s := range syms {
		if s.Section == 1 && (s.Kind == 7 || s.Kind == 9) && s.Size > 0 {
			for off := uint64(0); off < s.Size; off += 8 {
				bit := (s.Offset + off) / 8
				if bit < uint64(nbits) {
					mask[bit/8] |= 1 << (bit % 8)
				}
			}
		}
	}
	return int32(nbits), &mask[0], mask
}


// PclnFunc is one function entry of a module pclntab.
type PclnFunc struct {
	Funcoff  uint32 // offset of the _func record inside the pcln region
	Entryoff uint32 // raw entryoff (before the loader rebases it)
	Size     uint32 // size derived from the next raw ftab entry
}

// BuildPclnIndex indexes every function of a pclntab by name in O(nfunc).
// Looking functions up by name with the linear scan of FindFuncMaybe for each
// module text symbol is quadratic: with -myoskeepall the pclntab also contains
// every linked stdlib function, so large images (MinIO: tens of thousands of
// module text symbols x hundreds of thousands of pclntab functions) would take
// hours to load. The first function with a given name wins, matching
// FindFuncMaybe.
func BuildPclnIndex(pcln []byte) map[string]PclnFunc {
	index := make(map[string]PclnFunc)
	if len(pcln) < 72 {
		return index
	}
	funcnameOff := int(binary.LittleEndian.Uint64(pcln[32:]))
	pclnOff := int(binary.LittleEndian.Uint64(pcln[64:]))
	nfunc := int(binary.LittleEndian.Uint64(pcln[8:]))
	if pclnOff <= 0 || pclnOff > len(pcln) {
		return index
	}
	base := pcln[pclnOff:]
	for i := 0; i < nfunc; i++ {
		if (i+1)*8 > len(base) || i*8+8 > len(base) {
			break
		}
		e := binary.LittleEndian.Uint32(base[i*8:])
		fc := binary.LittleEndian.Uint32(base[i*8+4:])
		if int(fc) >= len(base) {
			continue
		}
		fn := base[int(fc):]
		if len(fn) < 8 {
			continue
		}
		nameOff := int32(binary.LittleEndian.Uint32(fn[4:]))
		start := funcnameOff + int(nameOff)
		if start < 0 || start >= len(pcln) {
			continue
		}
		end := start
		for end < len(pcln) && pcln[end] != 0 {
			end++
		}
		name := string(pcln[start:end])
		if _, ok := index[name]; ok {
			continue
		}
		next := e
		if i+1 < nfunc && (i+1)*8+4 <= len(base) {
			next = binary.LittleEndian.Uint32(base[(i+1)*8:])
		}
		index[name] = PclnFunc{Funcoff: fc, Entryoff: e, Size: next - e}
	}
	return index
}

// FindFunc locates a function in a Go pclntab by name.
func FindFunc(pcln []byte, name string) (funcoff, entryoff, size uint32) {
	fc, eo, sz, ok := FindFuncMaybe(pcln, name)
	if !ok {
		panic("function not found: " + name)
	}
	return fc, eo, sz
}

// FindFuncMaybe is FindFunc without panicking when the function is absent.
func FindFuncMaybe(pcln []byte, name string) (funcoff, entryoff, size uint32, ok bool) {
	funcnameOff := int(binary.LittleEndian.Uint64(pcln[32:]))
	pclnOff := int(binary.LittleEndian.Uint64(pcln[64:]))
	nfunc := int(binary.LittleEndian.Uint64(pcln[8:]))
	base := pcln[pclnOff:]
	for i := 0; i < nfunc; i++ {
		e := binary.LittleEndian.Uint32(base[i*8:])
		fc := binary.LittleEndian.Uint32(base[i*8+4:])
		fn := base[int(fc):]
		nameOff := int32(binary.LittleEndian.Uint32(fn[4:]))
		start := funcnameOff + int(nameOff)
		end := start
		for end < len(pcln) && pcln[end] != 0 {
			end++
		}
		if string(pcln[start:end]) == name {
			next := binary.LittleEndian.Uint32(base[(i+1)*8:])
			return fc, e, next - e, true
		}
	}
	return 0, 0, 0, false
}
