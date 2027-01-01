// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package myoscore

import (
	"fmt"
	"os"
	"strings"
	"unsafe"
)

// RelocSymbol is the OS-independent symbol view used by the relocator.
type RelocSymbol struct {
	Name    string
	Section uint32
	Offset  uint64
	Size    uint64
	Kind    uint32
	ABI     uint32
}

// RelocImport is the OS-independent import view used by the relocator.
type RelocImport struct {
	Name string
	ABI  uint32
	Sig  string
}

// Reloc is the OS-independent relocation record.
type Reloc struct {
	Section   uint32
	Offset    uint64
	Typ       uint32
	SymIndex  uint32
	ImportIdx uint32
	Addend    int64
}

// RelocState carries the loader-specific memory addresses plus the mutable
// tables used while applying relocations.
type RelocState struct {
	Base, DataBase uintptr
	TextSize       uintptr
	DataSize       uintptr
	SymAddr        []uintptr
	Syms           []RelocSymbol
	Imports        []RelocImport
	Relocs         []Reloc
	Exports        map[string]HostExport
	DepExports     map[string]HostExport // exports of declared dependency modules (cross-module imports)
	HostSigs       map[string]string
	SigAware       bool
	TypesBase      uintptr
	TypesLimit     uintptr
	HostOS         string // runtime.GOOS of the loading host
	Crossos        bool   // image built with GOOS=myos (16-byte TLS placeholder)

	NextTypeSlot  uintptr
	NextTramp     uintptr
	TrampLimit    uintptr // end of the call-trampoline area (0 = legacy fixed gap)
	TypeSlots     map[string]uintptr
	Tramps        map[string]uintptr
	CanonicalOffs map[int32]uintptr
}

func (s *RelocState) rewriteType(site uintptr, name string, exp HostExport) {
	start := site - 3
	b0 := *(*byte)(unsafe.Pointer(start))
	b1 := *(*byte)(unsafe.Pointer(start + 1))
	b2 := *(*byte)(unsafe.Pointer(start + 2))
	if b0 < 0x48 || b0 > 0x4f || b1 != 0x8d || (b2&0xc7) != 0x05 {
		panic("unexpected type load instruction")
	}
	slot, ok := s.TypeSlots[name]
	if !ok {
		slot = s.NextTypeSlot
		s.NextTypeSlot += 8
		*(*uint64)(unsafe.Pointer(slot)) = uint64(exp.Addr)
		s.TypeSlots[name] = slot
	}
	*(*byte)(unsafe.Pointer(start + 1)) = 0x8b
	*(*int32)(unsafe.Pointer(start + 3)) = int32(slot - (start + 7))
}

func (s *RelocState) allocTramp() uintptr {
	limit := s.TrampLimit
	if limit == 0 {
		limit = s.Base + s.TextSize + s.DataSize + 4096
	}
	if s.NextTramp+16 > limit {
		panic("trampoline area full")
	}
	t := s.NextTramp
	s.NextTramp += 16
	return t
}

// patchTLS rewrites a crossos TLS placeholder into the running host's
// g-from-TLS sequence. GOOS=myos code cannot know the host's TLS convention
// (Linux: FS:-8; Darwin: GS:0x30; Windows: runtime.tls_g + GS indirection +
// dereference), so the compiler/assembler emit a fixed slot
//
//	MOVQ (TLS), r   ; 64 <rex> 8b <modrm> 25 <disp32>   (9 bytes, R_TLS_LE at disp32)
//	MOVL $0, r      ; filler (5 bytes for AX..DI, 6 bytes for R8..R15)
//
// and the relocation site points at the disp32 field (instruction start = site-5).
// The slot is 14 or 15 bytes depending on the destination register's filler
// encoding; the loader overwrites the whole slot (Windows needs 14 bytes:
// MOVQ runtime.tls_g(IP), r; MOVQ GS:0(r), r; MOVQ 0(r), r). Native OS-targeted
// images carry only the 9-byte instruction, so only that much is patched.
func (s *RelocState) patchTLS(site uintptr) {
	start := site - 5
	b := unsafe.Slice((*byte)(unsafe.Pointer(start)), 15)
	if b[0] != 0x64 || b[2] != 0x8b || b[4] != 0x25 {
		panic("unexpected TLS placeholder instruction")
	}
	reg := int((b[1]>>2)&1)<<3 | int((b[3]>>3)&7)
	slot := 14
	if b[9] == 0x41 { // REX.B: filler is 41 BE imm32 (6 bytes)
		slot = 15
	}
	if !s.Crossos {
		slot = 9
	}
	out := make([]byte, slot)
	for i := range out {
		out[i] = 0x90
	}
	rexW := byte(0x48) | byte((reg>>3)<<2)
	switch s.HostOS {
	case "windows":
		tg, ok := s.Exports["runtime.tls_g"]
		if !ok {
			panic("crossos TLS: host export runtime.tls_g not found")
		}
		// MOVQ runtime.tls_g(IP), reg   (7 bytes)
		out[0] = rexW
		out[1] = 0x8b
		out[2] = 0x05 | byte((reg&7)<<3)
		*(*int32)(unsafe.Pointer(&out[3])) = int32(int64(tg.Addr) - int64(start+7))
		if os.Getenv("MYOS_LOAD_TRACE") != "" {
			fmt.Fprintf(os.Stderr, "trace: tls patch start=%#x reg=%d slot=%d tls_g=%#x tls_g_val=%#x\n", start, reg, slot, tg.Addr, *(*uint64)(unsafe.Pointer(tg.Addr)))
		}
		// MOVQ GS:0(reg), reg           (4 bytes)
		out[7] = 0x65
		out[8] = rexW | byte(reg>>3)
		out[9] = 0x8b
		out[10] = byte((reg&7)<<3) | byte(reg&7)
		// MOVQ 0(reg), reg              (3 bytes)
		out[11] = rexW | byte(reg>>3)
		out[12] = 0x8b
		out[13] = byte((reg&7)<<3) | byte(reg&7)
	case "darwin":
		// MOVQ GS:0x30, reg
		out[0] = 0x65
		out[1] = rexW
		out[2] = 0x8b
		out[3] = 0x04 | byte((reg&7)<<3)
		out[4] = 0x25
		*(*int32)(unsafe.Pointer(&out[5])) = 0x30
	default:
		// Linux and other ELF hosts: MOVQ FS:-8, reg
		out[0] = 0x64
		out[1] = rexW
		out[2] = 0x8b
		out[3] = 0x04 | byte((reg&7)<<3)
		out[4] = 0x25
		*(*int32)(unsafe.Pointer(&out[5])) = -8
	}
	copy(b[:slot], out)
}

// Relocate applies all module relocations. It is shared by the Linux and
// Windows loaders; only the memory addresses and export table differ.
func Relocate(s *RelocState) {
	if s.TypeSlots == nil {
		s.TypeSlots = map[string]uintptr{}
	}
	if s.Tramps == nil {
		s.Tramps = map[string]uintptr{}
	}
	if s.CanonicalOffs == nil {
		s.CanonicalOffs = map[int32]uintptr{}
	}
	trace := os.Getenv("MYOS_LOAD_TRACE") != ""
	for ri, r := range s.Relocs {
		if trace && ri%20000 == 0 {
			fmt.Fprintf(os.Stderr, "reloc %d/%d typ=%d sec=%d off=%d\n", ri, len(s.Relocs), r.Typ, r.Section, r.Offset)
		}
		site := s.Base + uintptr(r.Offset)
		if r.Section == 1 {
			site = s.DataBase + uintptr(r.Offset)
		}
		var target uintptr
		var hostTypeAddr uintptr
		typ := r.Typ & 0x7fff
		// Marker / reachability relocations carry no code or data to patch:
		// R_CALLIND (10), R_USEFIELD (21), R_USETYPE (22), R_USEIFACE (23),
		// R_USEIFACEMETHOD (24), R_USENAMEDMETHOD (25), R_KEEP (27) and the
		// DWARF/PE markers (99, 102). Real applications built from many
		// third-party packages carry R_KEEP/R_USETYPE relocations that the tiny
		// demo modules never produced.
		if typ == 10 || typ == 21 || typ == 22 || typ == 23 || typ == 24 || typ == 25 || typ == 27 || typ == 99 || typ == 102 {
			continue
		}
		if r.SymIndex != 0xffffffff && int(r.SymIndex) < len(s.SymAddr) {
			sname := s.Syms[r.SymIndex].Name
			if strings.HasPrefix(sname, "type:") {
				if exp, ok := s.Exports[sname]; ok && typ == 14 {
					s.rewriteType(site, sname, exp)
					continue
				}
			}
			if exp, ok := s.Exports[sname]; ok && typ == 7 {
				target = exp.Addr
			} else if strings.HasPrefix(sname, "type:") && !strings.HasPrefix(sname, "type:myos/") && (typ == 1 || typ == 5 || typ == 26) {
				if exp, ok := s.Exports[sname]; ok {
					if typ == 5 || typ == 26 {
						target = s.SymAddr[r.SymIndex]
						hostTypeAddr = exp.Addr
					} else {
						target = exp.Addr
					}
				} else {
					target = s.SymAddr[r.SymIndex]
				}
			} else {
				target = s.SymAddr[r.SymIndex]
			}
			if strings.HasPrefix(sname, "type:.namedata") {
				rs := s.Syms[r.SymIndex]
				synthetic := typ == 1 && r.Addend == 8 && r.Section == rs.Section && r.Offset == rs.Offset
				if !synthetic {
					target = s.SymAddr[r.SymIndex] + 8
				}
			}
		} else {
			if int(r.ImportIdx) >= len(s.Imports) {
				panic("bad import index")
			}
			imp := s.Imports[r.ImportIdx]
			name := imp.Name
			if name == "runtime.writeBarrier" {
				start := site - 2
				if *(*byte)(unsafe.Pointer(start)) != 0x83 || *(*byte)(unsafe.Pointer(start + 1)) != 0x3d {
					panic("unexpected writeBarrier instruction")
				}
				exp, ok := s.Exports[name]
				if !ok {
					panic("unresolved host export: " + name)
				}
				stub := s.allocTramp()
				*(*byte)(unsafe.Pointer(stub)) = 0x50
				*(*byte)(unsafe.Pointer(stub + 1)) = 0x48
				*(*byte)(unsafe.Pointer(stub + 2)) = 0xb8
				*(*uint64)(unsafe.Pointer(stub + 3)) = uint64(exp.Addr)
				*(*byte)(unsafe.Pointer(stub + 11)) = 0x83
				*(*byte)(unsafe.Pointer(stub + 12)) = 0x38
				*(*byte)(unsafe.Pointer(stub + 13)) = 0x00
				*(*byte)(unsafe.Pointer(stub + 14)) = 0x58
				*(*byte)(unsafe.Pointer(stub + 15)) = 0xc3
				*(*byte)(unsafe.Pointer(start)) = 0xe8
				*(*int32)(unsafe.Pointer(start + 1)) = int32(stub - (start + 5))
				*(*byte)(unsafe.Pointer(start + 5)) = 0x90
				*(*byte)(unsafe.Pointer(start + 6)) = 0x90
				continue
			}
			if typ == 23 {
				continue
			}
			if typ == 15 { // R_TLS_LE: crossos placeholder / native TLS instruction
				s.patchTLS(site)
				continue
			}
			var exp HostExport
			var ok bool
			if imp.ABI == 0 {
				// ABI0 import (module assembly CALL): bind the host ABI0 wrapper.
				exp, ok = s.Exports[name+"\x00abi0"]
			}
			if !ok {
				exp, ok = s.Exports[name]
			}
			fromDep := false
			if !ok {
				exp, ok = s.DepExports[name]
				fromDep = ok
			}
			if !ok {
				panic("unresolved host export: " + name)
			}
			if s.SigAware && !fromDep {
				if hsig, ok := s.HostSigs[name]; ok && hsig != "" {
					if imp.Sig == "" {
						panic("missing ABI signature for " + name)
					}
					if imp.Sig != hsig {
						panic(fmt.Sprintf("ABI signature mismatch for %s: image %q host %q", name, imp.Sig, hsig))
					}
				} else if imp.Sig != "" {
					panic(fmt.Sprintf("host has no ABI signature for %s (image %q)", name, imp.Sig))
				}
			}
			if typ == 7 && !strings.HasPrefix(name, "type:") && name != "runtime.morestack" && name != "runtime.morestack_noctxt" {
				if exp.ABI != 1 && !(imp.ABI == 0 && exp.ABI == 0) {
					panic(fmt.Sprintf("ABI mismatch for call %s: host %d (want ABIInternal 1)", name, exp.ABI))
				}
			} else if imp.ABI != 0 && exp.ABI != imp.ABI {
				panic(fmt.Sprintf("ABI mismatch for %s: image %d host %d", name, imp.ABI, exp.ABI))
			}
			if strings.HasPrefix(name, "type:") && r.Section == 0 {
				s.rewriteType(site, name, exp)
				continue
			}
			target = exp.Addr
			if typ == 7 {
					var tramp uintptr
					trampKey := name
					if imp.ABI == 0 {
						trampKey = name + "\x00abi0"
					}
					tramp, ok = s.Tramps[trampKey]
					if !ok {
						tramp = s.allocTramp()
						copy(unsafe.Slice((*byte)(unsafe.Pointer(tramp)), 14), []byte{0xff, 0x25, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
						*(*uint64)(unsafe.Pointer(tramp + 6)) = uint64(target)
						s.Tramps[trampKey] = tramp
					}
					target = tramp
			}
		}
		if trace && r.SymIndex != 0xffffffff && int(r.SymIndex) < len(s.Syms) && strings.HasPrefix(s.Syms[r.SymIndex].Name, "myos/asm") {
			fmt.Fprintf(os.Stderr, "trace: reloc site=%#x typ=%d target=%#x name=%s\n", site, typ, target, s.Syms[r.SymIndex].Name)
		}
		switch typ {
		case 7, 14:
			delta := int64(target) + r.Addend - int64(site+4)
			if delta < -(1<<31) || delta > (1<<31)-1 {
				panic(fmt.Sprintf("relocation overflow: type %d target %#x site %#x delta %d (modules must stay within +/-2GB for RIP-relative references)", typ, target, site, delta))
			}
			*(*int32)(unsafe.Pointer(site)) = int32(delta)
		case 1:
			*(*uint64)(unsafe.Pointer(site)) = uint64(target) + uint64(r.Addend)
		case 5, 26:
			var addrBase uintptr
			if r.SymIndex != 0xffffffff && int(r.SymIndex) < len(s.SymAddr) {
				ts := s.Syms[r.SymIndex]
				if ts.Section == 1 && target >= s.TypesBase && target < s.TypesLimit {
					addrBase = s.TypesBase
				} else if ts.Section == 0 {
					addrBase = s.Base
				}
			}
			if addrBase == 0 {
				for i, sym := range s.Syms {
					if sym.Section == r.Section && r.Offset >= sym.Offset && r.Offset < sym.Offset+sym.Size {
						addrBase = s.SymAddr[i]
						break
					}
				}
			}
			if addrBase == 0 {
				panic("R_ADDROFF: base not found")
			}
			off := int64(target) + r.Addend - int64(addrBase)
			if off < -1<<31 || off > 1<<31-1 {
				panic(fmt.Sprintf("R_ADDROFF out of range: %d", off))
			}
			if hostTypeAddr != 0 {
				s.CanonicalOffs[int32(off)] = hostTypeAddr
			}
			*(*uint32)(unsafe.Pointer(site)) = uint32(off)
		default:
			panic(fmt.Sprintf("unsupported reloc type %d", typ))
		}
	}
}
