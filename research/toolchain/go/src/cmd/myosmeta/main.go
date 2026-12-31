// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build windows

package main

import (
	"bytes"
	"cmd/myoscore"
	"cmd/myosmeta/mod46"
	_ "compress/gzip"
	_ "context"
	_ "crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "crypto/sha256"
	"debug/pe"
	_ "encoding/base64"
	"encoding/binary"
	_ "encoding/hex"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"internal/abi"
	"internal/poll"
	_ "io"
	_ "net"
	"os"
	"reflect"
	_ "regexp"
	"runtime"
	"runtime/debug"
	"sort"
	_ "sort"
	"strings"
	_ "sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

func callAdd(fn uintptr, a, b int) int

var hostSigs map[string]string

func hostManifestPath() string {
	if p := os.Getenv("MYOS_MANIFEST"); p != "" {
		return p
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		return exe + ".myosmanifest"
	}
	return "/init.myosmanifest"
}

//go:linkname runtimeGetItab runtime.getitab
func runtimeGetItab(inter *abi.InterfaceType, typ *abi.Type, canfail bool) *abi.ITab

type typeAssertionErrorMirror struct {
	iface, concrete, asserted unsafe.Pointer
	missingMethod             string
}

func tryGetItab(inter *abi.InterfaceType, typ *abi.Type) (it *abi.ITab, msg string) {
	defer func() {
		if r := recover(); r != nil {
			v := reflect.ValueOf(r)
			if v.Kind() == reflect.Pointer {
				m := (*typeAssertionErrorMirror)(unsafe.Pointer(v.Pointer()))
				msg = "missingMethod=" + m.missingMethod
			} else {
				msg = fmt.Sprint(r)
			}
		}
	}()
	return runtimeGetItab(inter, typ, false), ""
}

func hostAnchor() {}

func hostTypePtr(t reflect.Type) uintptr { return myoscore.HostTypePtr(t) }

func hostEqualFunc(t reflect.Type) uintptr {
	at := (*abi.Type)(unsafe.Pointer(hostTypePtr(t)))
	return *(*uintptr)(unsafe.Pointer(&at.Equal))
}

var hostMemequal0Func = hostMemequal0

func hostMemequal0Funcval() uintptr {
	return *(*uintptr)(unsafe.Pointer(&hostMemequal0Func))
}

type hostExport = myoscore.HostExport

func hostExports(syms map[string]uintptr, hostBase uintptr, manifest *myoscore.Manifest) map[string]hostExport {
	manual := map[string]hostExport{
		"runtime.memequal0·f":  {ABI: 0, Addr: hostMemequal0Funcval()},
		"runtime.memequal64·f": {ABI: 0, Addr: hostEqualFunc(reflect.TypeOf(0))},
		"runtime.interequal·f": {ABI: 0, Addr: hostEqualFunc(reflect.TypeOf((*any)(nil)).Elem())},
	}
	return myoscore.BuildHostExports(syms, hostBase, manifest, manual)
}

//go:linkname hostMorestack runtime.morestack_noctxt
func hostMorestack()

//go:linkname hostMakeslice runtime.makeslice
func hostMakeslice(et unsafe.Pointer, length, capacity int) unsafe.Pointer

// hostPanicwrap provides the runtime.panicwrap entry used by module method
// wrappers (value method invoked through a nil pointer). The standard runtime
// symbol is linkname-restricted, so the host loader owns this implementation.
//
//go:noinline
func hostPanicwrap() {
	panic("runtime error: value method called using nil pointer")
}

// hostMemequal0 provides runtime.memequal0 for zero-sized type equality.
//
//go:noinline
func hostMemequal0(a, b unsafe.Pointer) bool { return true }

// hostMemequal provides runtime.memequal for module type equality (arrays,
// structs and other aggregate types).
//
//go:noinline
func hostMemequal(a, b unsafe.Pointer, size uintptr) bool {
	return bytes.Equal(unsafe.Slice((*byte)(a), size), unsafe.Slice((*byte)(b), size))
}

// hostZerobase provides runtime.zerobase for zero-sized objects.
var hostZerobase [8]byte

// hostZeroVal provides runtime.zeroVal for interface zero values.
var hostZeroVal [1024]byte

// hostForceTypeAssert keeps runtime.typeAssert and runtime.panicdottypeI in
// the host binary (module type assertions link against them).
//
//go:noinline
func hostForceTypeAssert() int {
	var x any = hostI
	if i, ok := x.(mod46.I); ok {
		return i.M()
	}
	return 0
}

// hostForceInterfaceSwitch keeps runtime.interfaceSwitch and
// runtime.emptyInterfaceSwitchCache in the host binary.
//
//go:noinline
func hostForceInterfaceSwitch(x any) int {
	switch x.(type) {
	case fmt.Stringer:
		return 1
	case int:
		return 2
	default:
		return 0
	}
}

func tryCallAdd(fn uintptr) (r int, err any) {
	defer func() { err = recover() }()
	r = callAdd(fn, 0, 0)
	return
}

var hostGCBits02 = [8]byte{0x02}
var hostGCBits04 = [8]byte{0x04}
var hostGCBits0f06 = [8]byte{0x0f, 0x06}
var hostI mod46.I = mod46.MakeI()

func forceInterface() int {
	return hostI.M()
}

func forceTypeAssert() int {
	var x any = 42
	return x.(int)
}

func forceGC() {
	runtime.GC()
}

var hostGCBits0f = [8]byte{0x0f}
var hostClosureType = reflect.StructOf([]reflect.StructField{
	{Name: "F", Type: reflect.TypeOf(uintptr(0))},
	{Name: "X0", Type: reflect.TypeOf(make(chan int))},
})

func findSymbol(f *pe.File, name string) *pe.Symbol {
	for _, s := range f.Symbols {
		if s.Name == name {
			return s
		}
	}
	panic("symbol not found: " + name)
}

func readSym(f *pe.File, sym *pe.Symbol, n int) []byte {
	if sym.SectionNumber <= 0 || int(sym.SectionNumber) > len(f.Sections) {
		panic("bad section number")
	}
	s := f.Sections[sym.SectionNumber-1]
	d, err := s.Data()
	if err != nil {
		panic(err)
	}
	off := int(sym.Value)
	if off < 0 || off+n > len(d) {
		panic(fmt.Sprintf("symbol %s range [%x,%x) outside section %s len %x", sym.Name, off, off+n, s.Name, len(d)))
	}
	return d[off : off+n]
}

func hostSymbols() (map[string]uintptr, uintptr) {
	exe, err := os.Executable()
	if err != nil {
		panic(err)
	}
	f, err := pe.Open(exe)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	anchorSym := findSymbol(f, "main.hostAnchor")
	anchorRVA := uint64(f.Sections[anchorSym.SectionNumber-1].VirtualAddress) + uint64(anchorSym.Value)
	anchorAddr := reflect.ValueOf(hostAnchor).Pointer()
	base := anchorAddr - uintptr(anchorRVA)
	syms := make(map[string]uintptr, len(f.Symbols))
	for _, s := range f.Symbols {
		if s.Name == "" || s.SectionNumber <= 0 {
			continue
		}
		sec := f.Sections[s.SectionNumber-1]
		rva := uint64(sec.VirtualAddress) + uint64(s.Value)
		if _, ok := syms[s.Name]; !ok {
			syms[s.Name] = base + uintptr(rva)
		}
	}
	return syms, base
}

var mapViewOfFileExProc = syscall.NewLazyDLL("kernel32.dll").NewProc("MapViewOfFileEx")

func mapMemory(size uintptr, anchor uintptr) (uintptr, syscall.Handle, error) {
	const page = 4096
	if size == 0 {
		size = 1
	}
	size = (size + page - 1) &^ (page - 1)
	h, err := syscall.CreateFileMapping(syscall.InvalidHandle, nil, 0x40, 0, uint32(size), nil)
	if err != nil {
		return 0, 0, err
	}
	// Modules reference each other's data with 32-bit RIP-relative (R_PCREL)
	// relocations, so every module must stay within +/-2GB of every other
	// module AND of the host symbols it imports directly (host data/types).
	// Place modules in a compact window on one side of the anchor: anchor +
	// 0x10000000 + k*0x4000000 (64MB stride). The first ~15 modules then live
	// in a 1GB window within 1.3GB of the anchor, so cross-module and
	// module->host R_PCREL offsets always fit in int32. (Earlier code tried
	// +/-0x40000000 first: with two modules the second landed 2GB away from
	// the first and cross-module data reads silently overflowed.)
	const (
		winBase  = 0x10000000
		winStep  = 0x04000000
		winSlots = 15
	)
	var cands []int64
	for k := 0; k < winSlots; k++ {
		cands = append(cands, winBase+int64(k)*winStep)
	}
	for _, delta := range []int64{0x40000000, -0x40000000, 0x20000000, -0x20000000, 0x10000000, -0x10000000} {
		cands = append(cands, delta)
	}
	for _, delta := range cands {
		c := int64(anchor) + delta
		if c < 0x10000 || c > 0x7fff00000000 {
			continue
		}
		base := (uintptr(c) + 0xffff) &^ 0xffff
		diff := int64(base) - int64(anchor)
		if diff < -0x7f000000 || diff > 0x7f000000 {
			continue
		}
		r, _, _ := mapViewOfFileExProc.Call(uintptr(h), 0x2|0x20, 0, 0, uintptr(size), base)
		if r != 0 {
			diff = int64(r) - int64(anchor)
			if diff >= -0x7f000000 && diff <= 0x7f000000 {
				return r, h, nil
			}
			syscall.UnmapViewOfFile(r)
		}
	}
	addr, err := syscall.MapViewOfFile(h, 0x2|0x20, 0, 0, size)
	if err != nil {
		return 0, h, err
	}
	return addr, h, nil
}

type pcHeader = myoscore.PCHeader
type functab = myoscore.Functab
type textsect = myoscore.Textsect
type bitvector = myoscore.BitVector
type modulehash = myoscore.Modulehash
type typeOff = myoscore.TypeOff
type ptabEntry = myoscore.PtabEntry
type initTask = myoscore.InitTask
type itab = myoscore.Itab
type _type = myoscore.Type
type moduledata = myoscore.ModuleData

var (
	gcDummy           byte
	moduleGCMasks     [][]byte
	loadedModules     []*loadedModule
	unloadTestRef     uintptr
	unloadTestClosure func()
	unloadTestSlice   []unsafe.Pointer
)

func alignUp(x, a uintptr) uintptr { return (x + a - 1) &^ (a - 1) }

func scratchBudget(img myImage) (typeSlotBytes, trampBytes uintptr) {
	nTypes, nTramps := 0, 0
	seenTypes := map[string]bool{}
	for _, r := range img.relocs {
		typ := r.typ & 0x7fff
		name := ""
		if r.symIndex != 0xffffffff && int(r.symIndex) < len(img.syms) {
			name = img.syms[r.symIndex].name
		} else if r.importIdx != 0xffffffff && int(r.importIdx) < len(img.imports) {
			name = img.imports[r.importIdx].name
		}
		if typ == 14 && strings.HasPrefix(name, "type:") {
			if !seenTypes[name] {
				seenTypes[name] = true
				nTypes++
			}
		}
		if r.importIdx != 0xffffffff && int(r.importIdx) < len(img.imports) {
			iname := img.imports[r.importIdx].name
			if iname == "runtime.writeBarrier" {
				nTramps++
			} else if typ == 7 && !strings.HasPrefix(iname, "type:") && iname != "runtime.morestack" && iname != "runtime.morestack_noctxt" {
				nTramps++
			}
		}
	}
	// Over-provision: one 8-byte slot per distinct host-type name used by a
	// type-load reloc (module-local names included, they cost nothing) and one
	// 16-byte trampoline per host-call reloc (not just per distinct name) plus
	// one per writeBarrier site and 32 spare trampolines.
	return alignUp(uintptr(8*(nTypes+32)), 16), alignUp(uintptr(16*(nTramps+32)), 16)
}

func findFunc(pcln []byte, name string) (funcoff, entryoff, size uint32) {
	return myoscore.FindFunc(pcln, name)
}

func findFuncMaybe(pcln []byte, name string) (funcoff, entryoff, size uint32, ok bool) {
	return myoscore.FindFuncMaybe(pcln, name)
}

type imgSection struct{ data []byte }
type imgSymbol struct {
	name         string
	section      uint32
	offset, size uint64
	kind, abi    uint32
}
type imgImport struct {
	name string
	abi  uint32
	sig  string
}
type imgReloc struct {
	section             uint32
	offset              uint64
	typ                 uint32
	symIndex, importIdx uint32
	addend              int64
}
type myImage struct {
	sections     []imgSection
	syms         []imgSymbol
	imports      []imgImport
	relocs       []imgReloc
	sigAware     bool
	target       string
	host         string
	abiMode      string
	goos         string
	moduleName   string
	deps         []myoscore.ImageDep
	abi          string
	pclntab      []byte
	gofuncOffset int
	entry        int
	// Go 1.27 contiguous types region metadata (image record 11).
	typeDescLen uint64
	itabOffset  uint64
	itabSize    uint64
	// Precise GC pointer bitmap for the data section (image record 17).
	gcMask []byte
}

func buildDataGCMask(img myImage, dataLen int) bitvector {
	if len(img.gcMask) > 0 {
		// Precise bitmap computed by the linker from the Go types of the data
		// symbols (image record 17).
		n := int32(dataLen / 8)
		moduleGCMasks = append(moduleGCMasks, img.gcMask)
		return bitvector{N: n, ByteData: &img.gcMask[0]}
	}
	// Legacy images without record 17: conservative fallback (every word of
	// every SDATA/SBSS symbol is treated as a pointer).
	syms := make([]myoscore.GCSymbol, len(img.syms))
	for i, s := range img.syms {
		syms[i] = myoscore.GCSymbol{Section: s.section, Offset: s.offset, Size: s.size, Kind: s.kind}
	}
	n, bd, mask := myoscore.BuildDataGCMask(syms, dataLen)
	if mask != nil {
		moduleGCMasks = append(moduleGCMasks, mask)
	}
	return bitvector{N: n, ByteData: bd}
}

func readString(b []byte, off *int) string {
	return myoscore.ReadString(b, off)
}

type imageBuilder struct {
	img    *myImage
	sigIdx int
}

func (b *imageBuilder) AddSection(data []byte) {
	b.img.sections = append(b.img.sections, imgSection{data: data})
}
func (b *imageBuilder) AddSymbol(name string, section uint32, offset, size uint64, kind, abi uint32) {
	b.img.syms = append(b.img.syms, imgSymbol{name: name, section: section, offset: offset, size: size, kind: kind, abi: abi})
}
func (b *imageBuilder) AddImport(name string, abi uint32) {
	b.img.imports = append(b.img.imports, imgImport{name: name, abi: abi})
}
func (b *imageBuilder) AddImportSig(name, sig string) {
	b.img.sigAware = true
	// The signature record lists imports in the same order as the import
	// records. Names may repeat (the same host function imported once per ABI:
	// ABIInternal for Go callers, ABI0 for module assembly callers), so assign
	// by position first and fall back to the first matching unsiged entry.
	if b.sigIdx < len(b.img.imports) && b.img.imports[b.sigIdx].name == name {
		b.img.imports[b.sigIdx].sig = sig
		b.sigIdx++
		return
	}
	for i := range b.img.imports {
		if b.img.imports[i].name == name && b.img.imports[i].sig == "" {
			b.img.imports[i].sig = sig
			return
		}
	}
}
func (b *imageBuilder) AddReloc(section uint32, offset uint64, typ uint32, symIndex, importIdx uint32, addend int64) {
	b.img.relocs = append(b.img.relocs, imgReloc{section: section, offset: offset, typ: typ, symIndex: symIndex, importIdx: importIdx, addend: addend})
}
func (b *imageBuilder) SetTarget(target string)       { b.img.target = target }
func (b *imageBuilder) SetHost(host string)           { b.img.host = host }
func (b *imageBuilder) SetAbiMode(abi string)         { b.img.abiMode = abi }
func (b *imageBuilder) SetGoos(goos string)           { b.img.goos = goos }
func (b *imageBuilder) SetModuleName(n string)        { b.img.moduleName = n }
func (b *imageBuilder) SetDeps(d []myoscore.ImageDep) { b.img.deps = d }
func (b *imageBuilder) SetABI(abi string)             { b.img.abi = abi }
func (b *imageBuilder) SetPclntab(data []byte)        { b.img.pclntab = data }
func (b *imageBuilder) SetDataGCMask(data []byte)   { b.img.gcMask = data }
func (b *imageBuilder) SetGofuncOffset(off int)       { b.img.gofuncOffset = off }
func (b *imageBuilder) SetEntry(entry int)            { b.img.entry = entry }
func (b *imageBuilder) SetTypesInfo(typeDescLen, itabOffset, itabSize uint64) {
	b.img.typeDescLen = typeDescLen
	b.img.itabOffset = itabOffset
	b.img.itabSize = itabSize
}

func loadImage(path string) myImage {
	b, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	var img myImage
	if err := myoscore.ParseImage(b, runtime.GOOS+"/"+runtime.GOARCH, &imageBuilder{img: &img}); err != nil {
		panic(err)
	}
	if img.abi != "" && img.abi != runtime.Version()+"/"+runtime.GOARCH {
		panic("ABI mismatch: image " + img.abi + " host " + runtime.Version() + "/" + runtime.GOARCH)
	}
	if err := myoscore.ValidateHost(img.target, img.host, img.abiMode, img.goos, runtime.GOOS, runtime.GOARCH); err != nil {
		panic(err.Error())
	}
	return img
}

func forceClosure() int {
	ch := make(chan int, 1)
	go func() { ch <- 42 }()
	return <-ch
}

var forceCh chan int

func forceSend() { forceCh <- 42 }

func forceGoroutine() int {
	forceCh = make(chan int, 1)
	go forceSend()
	return <-forceCh
}

//go:noinline
func forceSelect() int {
	ch1 := make(chan int, 1)
	ch1 <- 1
	ch2 := make(chan int, 1)
	select {
	case v := <-ch1:
		return v
	case v := <-ch2:
		return v
	}
}

//go:noinline
func forceSelectNbrecv() int {
	ch := make(chan int, 1)
	select {
	case <-ch:
		return 1
	default:
		return 0
	}
}

func forceChannel() int {
	ch := make(chan int, 1)
	ch <- 42
	v := <-ch
	close(ch)
	for range ch {
	}
	return v
}

func forceMap() int {
	m := make(map[int]int, 4)
	m[1] = 42
	m[2] = 7
	delete(m, 1)
	sum := 0
	for k, v := range m {
		sum += k + v
	}
	return sum
}

func forceDeferSlow() (r int) {
	for i := 0; i < 2; i++ {
		defer func() { r++ }()
	}
	return r
}

func forceRecover() (r int) {
	defer func() {
		if recover() != nil {
			r = 1
		}
	}()
	panic("force")
}

// moduleEntryAddr returns the module's entry function used by the host-side
// conformance harness and benchmarks. Modules are normal Go programs (entry
// main.main, which returns nothing); the tests drive the module's exported
// function (main.Run / main.SumSlice / main.MaxInt / main.Save) by symbol.
func moduleEntryAddr(lm *loadedModule) uintptr {
	sym := "main.Run"
	switch lm.moduleName {
	case "myos/mod8":
		sym = "main.SumSlice"
	case "myos/mod14":
		sym = "main.MaxInt"
	case "myos/mod72", "myos/mod73", "myos/mod74":
		sym = "main.Save"
	}
	if a, ok := lm.syms[sym]; ok {
		return a
	}
	return lm.entryAddr
}

// moduleResultAddr returns the module function whose return value the
// scripted host tests compare (main.Run). The image entry main.main returns
// nothing.
func moduleResultAddr(lm *loadedModule) uintptr {
	if a, ok := lm.syms["main.Run"]; ok {
		return a
	}
	return lm.entryAddr
}

type harnessEnv struct {
	entryName  string
	moduleName string
	entryAddr  uintptr
	syms      map[string]uintptr
	offsets   map[string]uint64
	gcData    *uint8
}

func (e *harnessEnv) EntryName() string                   { return e.entryName }
func (e *harnessEnv) ModuleName() string                  { return e.moduleName }
func (e *harnessEnv) EntryAddr() uintptr                  { return e.entryAddr }
func (e *harnessEnv) Call(fn uintptr, a, b int) int       { return callAdd(fn, a, b) }
func (e *harnessEnv) SymAddr(name string) (uintptr, bool) { v, ok := e.syms[name]; return v, ok }
func (e *harnessEnv) SymInt(name string) (int, bool) {
	v, ok := e.syms[name]
	if !ok {
		return 0, false
	}
	return *(*int)(unsafe.Pointer(v)), true
}
func (e *harnessEnv) SymOffset(name string) (uint64, bool) { v, ok := e.offsets[name]; return v, ok }
func (e *harnessEnv) GCDataByte(bit uintptr) (uint8, bool) {
	if e.gcData == nil {
		return 0, false
	}
	return *(*uint8)(unsafe.Add(unsafe.Pointer(e.gcData), bit/8)), true
}
func (e *harnessEnv) UringStats() (bool, uint64, uint64) { return false, 0, 0 }

type loadedModule struct {
	md           *moduledata
	entryName    string
	entryAddr    uintptr
	syms         map[string]uintptr
	offsets      map[string]uint64
	target       string
	path         string
	moduleName   string
	host         string
	imageSHA     string
	exportABI    map[string]uint32
	depRefs      []any
	depLines     []string
	pclnData     []byte
	ftabData     []functab
	findFuncData []byte
	mem          []byte
	base         uintptr
	mapSize      uintptr
	mapHandle    uintptr
	scanSkips    []uintptr
}

var (
	createNamedPipeProc     = syscall.NewLazyDLL("kernel32.dll").NewProc("CreateNamedPipeW")
	getOverlappedResultProc = syscall.NewLazyDLL("kernel32.dll").NewProc("GetOverlappedResult")
)

// windowsIOCPCancelSelfTest creates a connected named pipe, starts a pending
// overlapped read on the server end, cancels it with CancelIoEx, and checks
// that GetOverlappedResult reports ERROR_OPERATION_ABORTED.
func windowsIOCPCancelSelfTest() error {
	name := fmt.Sprintf(`\\.\\pipe\myos-cancel-%d-%d`, os.Getpid(), time.Now().UnixNano())
	namep, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	r, _, callErr := createNamedPipeProc.Call(uintptr(unsafe.Pointer(namep)), 0x1|0x40000000, 0, 1, 4096, 4096, 0, 0)
	if r == 0 || r == ^uintptr(0) {
		return callErr
	}
	server := syscall.Handle(r)
	defer syscall.CloseHandle(server)
	client, err := syscall.CreateFile(namep, syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(client)
	var ov syscall.Overlapped
	var n uint32
	buf := make([]byte, 16)
	err = syscall.ReadFile(server, buf, &n, &ov)
	if err == nil {
		return fmt.Errorf("named pipe read completed immediately")
	}
	if err != syscall.ERROR_IO_PENDING {
		return err
	}
	if err := syscall.CancelIoEx(server, &ov); err != nil {
		return err
	}
	r, _, resultErr := getOverlappedResultProc.Call(uintptr(server), uintptr(unsafe.Pointer(&ov)), uintptr(unsafe.Pointer(&n)), 1)
	if r != 0 {
		return fmt.Errorf("overlapped read completed after cancel")
	}
	if resultErr != syscall.ERROR_OPERATION_ABORTED {
		return resultErr
	}
	return nil
}

// ctlHost adapts the loader to the module-management command interpreter.
type ctlHost struct{ exports map[string]hostExport }

var ctlHeld []unsafe.Pointer

func (h ctlHost) Load(path string) (entryName string, entryAddr uintptr, token any, err error) {
	// A bad or missing image (or a malformed module) must be reported to the
	// console as an error, never crash the host.
	defer func() {
		if r := recover(); r != nil {
			entryName, entryAddr, token = "", 0, nil
			err = fmt.Errorf("%v", r)
		}
	}()
	lm := loadModule(path, h.exports)
	loadedModules = append(loadedModules, lm)
	return lm.entryName, lm.entryAddr, lm, nil
}
func (ctlHost) Call(addr uintptr, a, b int) int { return callAdd(addr, a, b) }
func (ctlHost) Sym(token any, name string) (uintptr, bool) {
	lm, ok := token.(*loadedModule)
	if !ok {
		return 0, false
	}
	v, ok := lm.syms[name]
	return v, ok
}
// ModuleName returns the Go module path stored in the loaded image (record
// 15, e.g. "myos/wecron"), used by the console's list/tabs/pane titles.
func (ctlHost) ModuleName(token any) string {
	lm, ok := token.(*loadedModule)
	if !ok {
		return ""
	}
	return lm.moduleName
}

func (ctlHost) Unload(token any) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	lm, ok := token.(*loadedModule)
	if !ok {
		return fmt.Errorf("bad module token")
	}
	for _, other := range loadedModules {
		if other == nil || other == lm || other.md == nil {
			continue
		}
		for _, d := range other.depRefs {
			if d == lm {
				return fmt.Errorf("dependency in use: module %s is required by loaded module %s; unload it first", lm.moduleName, other.moduleName)
			}
		}
	}
	return unloadModule(lm)
}

// Deps reports the module image's declared dependencies and how they resolved.
func (ctlHost) Deps(token any) []string {
	lm, ok := token.(*loadedModule)
	if !ok {
		return nil
	}
	return lm.depLines
}

// Dependents returns the module names of loaded modules that depend on lm.
func (ctlHost) Dependents(token any) []string {
	lm, ok := token.(*loadedModule)
	if !ok {
		return nil
	}
	var out []string
	for _, other := range loadedModules {
		if other == nil || other == lm || other.md == nil {
			continue
		}
		for _, d := range other.depRefs {
			if d == lm {
				out = append(out, other.moduleName)
				break
			}
		}
	}
	return out
}
func (ctlHost) Hold(addr uintptr) { ctlHeld = append(ctlHeld, unsafe.Pointer(addr)) }
func (ctlHost) Drop(addr uintptr) {
	for i, v := range ctlHeld {
		if uintptr(v) == addr {
			copy(ctlHeld[i:], ctlHeld[i+1:])
			ctlHeld[len(ctlHeld)-1] = nil
			ctlHeld = ctlHeld[:len(ctlHeld)-1]
			return
		}
	}
}

// myosHostTestMode reports whether the host is running one of the scripted
// self-test modes used by CI. Those modes run a fixed sequence and exit when it
// is done; every other mode keeps the host alive until it decides to exit.
func myosHostTestMode() bool {
	for _, k := range []string{
		"MYOS_TEST", "MYOS_BENCH", "MYOS_IMAGES", "MYOS_DYNAMIC_LOAD",
		"MYOS_UNLOAD_TYPED_TEST", "MYOS_UNLOAD_REFUSE_TEST", "MYOS_ROUTE_TEST",
		"MYOS_UNLOAD_TEST", "MYOS_BAD_SIG", "MYOS_WINDOWS_CANCEL_TEST",
		"MYOS_URING_CANCEL_TEST", "MYOS_URING_READ_CANCEL_TEST",
		"MYOS_URING_FILE_CANCEL_TEST",
	} {
		if os.Getenv(k) != "" {
			return true
		}
	}
	return false
}

// hostExit exits the host process by its own decision (never on behalf of a
// module): the module exit hook is cleared first so the host's own os.Exit is
// not intercepted.
func hostExit(code int) {
	os.MyOSExitHook = nil
	os.Exit(code)
}

func main() {
	// Module file I/O calls the host standard library; enable the
	// asynchronous regular-file backend (io_uring / IOCP) for this process.
	poll.MyOSAsyncFiles = true

	// A module must never be able to terminate the host: while module code
	// runs, os.Exit (including log.Fatal) is intercepted by this hook and
	// turned into a panic that the module-call wrapper recovers and reports.
	// The host exits only when it decides to (quit/exit command, /admin/quit,
	// EOF, Ctrl+C, or the end of a scripted self-test).
	os.MyOSExitHook = func(code int) { panic(myoscore.ModuleExitPanic{Code: code}) }
	if os.Getenv("MYOS_WINDOWS_CANCEL_TEST") != "" {
		if err := windowsIOCPCancelSelfTest(); err != nil {
			panic(err)
		}
		fmt.Println("myos-windows-cancel-ok")
	}
	forceInterface()
	hostForceTypeAssert()
	hostForceInterfaceSwitch(hostI)
	forceTypeAssert()
	forceGC()
	forceClosure()
	forceGoroutine()
	forceSelect()
	forceSelectNbrecv()
	forceChannel()
	forceMap()
	forceDeferSlow()
	forceRecover()
	if os.Getenv("MYOS_IMAGES") == "" && len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: myosmeta <image.myx>")
		hostExit(2)
	}
	syms, hostBase := hostSymbols()
	manifest, err := myoscore.LoadManifestChecked(hostManifestPath())
	if err != nil {
		panic(err)
	}
	if err := manifest.ValidateHostBuildID(); err != nil {
		panic(err)
	}
	exports := hostExports(syms, hostBase, manifest)
	hostSigs = myoscore.ManifestSigs(manifest)
	if bad := os.Getenv("MYOS_BAD_SIG"); bad != "" {
		if hostSigs == nil {
			hostSigs = map[string]string{}
		}
		hostSigs[bad] = "type:func(myos-invalid-signature)"
	}
	if strings.ToUpper("x") != "X" {
		panic("strings.ToUpper sanity check")
	}
	runtime.MyOSUnloadDebug = os.Getenv("MYOS_UNLOAD_DEBUG") != ""
	runtime.MyOSDebugItab = os.Getenv("MYOS_DEBUG_ITAB") != ""
	if len(os.Args) > 1 && os.Args[1] == "ctl" {
		script := ""
		if len(os.Args) > 2 {
			script = os.Args[2]
		}
		if err := myoscore.RunConsole(ctlHost{exports: exports}, script, nil, nil); err != nil {
			panic(err)
		}
		return
	}
	if !myosHostTestMode() {
		// Normal run: every image given on the command line is loaded and
		// started as a module in its own goroutine with its own virtual
		// terminal, then the module-management console runs until the host
		// decides to exit (quit/exit, Ctrl+D on an empty command line, or EOF).
		// A module that keeps running keeps running; a module that returns is
		// finished; the host has no special modes that alter module behaviour.
		var images []string
		for _, a := range os.Args[1:] {
			if strings.TrimSpace(a) != "" && !strings.HasPrefix(a, "-") {
				images = append(images, a)
			}
		}
		if len(images) == 0 {
			fmt.Fprintln(os.Stderr, "usage: loader <image.myx> [image.myx ...] | ctl [script]")
			hostExit(2)
		}
		if err := myoscore.RunConsole(ctlHost{exports: exports}, "", images, nil); err != nil {
			panic(err)
		}
		return
	}
	if syms["runtime.morestack_noctxt"] != reflect.ValueOf(hostMorestack).Pointer() {
		panic("host symbol base mismatch")
	}
	paths := []string{}
	if p := os.Getenv("MYOS_IMAGES"); p != "" {
		paths = strings.Split(p, ",")
	} else {
		paths = []string{os.Args[1]}
	}
	dynamic := os.Getenv("MYOS_DYNAMIC_LOAD") != ""
	limit := len(paths)
	if dynamic {
		limit = 1
	}
	var loaded []*loadedModule
	for i, p := range paths {
		if i >= limit {
			break
		}
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		lm := loadModule(p, exports)
		loaded = append(loaded, lm)
		loadedModules = append(loadedModules, lm)
	}
	if len(loaded) == 0 {
		panic("no image")
	}
	if dynamic && len(loaded) == 1 {
		fmt.Printf("dynamic-gen1=%d\n", callAdd(moduleResultAddr(loaded[0]), 0, 0))
	}
	fmt.Printf("hostBase=%x makeslice=%x morestack=%x export-makeslice=%x export-morestack=%x target=%q\n", hostBase, syms["runtime.makeslice"], syms["runtime.morestack_noctxt"], exports["runtime.makeslice"].Addr, exports["runtime.morestack_noctxt"].Addr, loaded[0].target)
	if len(loaded) > 1 || (dynamic && len(paths) > 1) {
		if dynamic {
			for _, p := range paths[1:] {
				p = strings.TrimSpace(p)
				if p == "" {
					continue
				}
				lm := loadModule(p, exports)
				loaded = append(loaded, lm)
				loadedModules = append(loadedModules, lm)
			}
		}
		fmt.Printf("hot-modules=%d\n", len(loaded))
		if len(loaded) >= 2 {
			for gi := 0; gi < 2; gi++ {
				lm := loaded[gi]
				pkg := lm.entryName[:strings.LastIndex(lm.entryName, ".")+1]
				if t, ok := lm.syms[pkg+"Type"]; ok && t != 0 {
					fmt.Printf("hot-gen%d-type=%d\n", gi+1, callAdd(t, 0, 0))
				}
				if it, ok := lm.syms[pkg+"Itab"]; ok && it != 0 {
					fmt.Printf("hot-gen%d-itab=%d\n", gi+1, callAdd(it, 0, 0))
				}
			}
		}
		mgr := myoscore.NewGenerationManager()
		var gens []*myoscore.Generation
		modsByGen := map[uint64]*loadedModule{}
		for _, lm := range loaded {
			g := mgr.Add(lm.entryName)
			gens = append(gens, g)
			modsByGen[g.ID] = lm
		}
		if err := mgr.Activate(gens[0].ID); err != nil {
			panic(err)
		}
		callCurrent := func() int {
			g, err := mgr.Acquire()
			if err != nil {
				panic(err)
			}
			r := callAdd(moduleResultAddr(modsByGen[g.ID]), 0, 0)
			mgr.Release(g)
			return r
		}
		oldGen, err := mgr.Acquire()
		if err != nil {
			panic(err)
		}
		fmt.Printf("hot-gen1=%d\n", callAdd(moduleResultAddr(loaded[0]), 0, 0))
		if err := mgr.Switch(gens[1].ID); err != nil {
			panic(err)
		}
		fmt.Printf("hot-gen2=%d\n", callCurrent())
		if err := mgr.Retire(gens[0].ID); err != myoscore.ErrGenBusy {
			panic("expected busy when retiring a generation with an in-flight caller")
		}
		fmt.Println("hot-busy-ok")
		if err := mgr.Rollback(); err != nil {
			panic(err)
		}
		fmt.Printf("hot-rollback=%d\n", callCurrent())
		if err := mgr.Switch(gens[1].ID); err != nil {
			panic(err)
		}
		mgr.Release(oldGen)
		if err := mgr.Drain(gens[0].ID); err != nil {
			panic(err)
		}
		if err := mgr.Retire(gens[0].ID); err != nil {
			panic(err)
		}
		fmt.Println("hot-retire-ok")
		fmt.Printf("hot-gen2-after-retire=%d\n", callCurrent())
		fmt.Println("module-hot-update-ok")
		if os.Getenv("MYOS_ROUTE_TEST") != "" && len(loaded) >= 2 {
			rm := myoscore.NewGenerationManager()
			rg1 := rm.Add(loaded[0].entryName)
			rg2 := rm.Add(loaded[1].entryName)
			routeMods := map[uint64]*loadedModule{rg1.ID: loaded[0], rg2.ID: loaded[1]}
			if err := rm.SetRoute("a", rg1.ID); err != nil {
				panic(err)
			}
			if err := rm.SetRoute("b", rg2.ID); err != nil {
				panic(err)
			}
			callRoute := func(route string) int {
				g, err := rm.AcquireRoute(route)
				if err != nil {
					panic(err)
				}
				r := callAdd(moduleResultAddr(routeMods[g.ID]), 0, 0)
				rm.Release(g)
				return r
			}
			if callRoute("a") != 1 || callRoute("b") != 2 {
				panic("route initial target mismatch")
			}
			if err := rm.SwitchRoute("a", rg2.ID); err != nil {
				panic(err)
			}
			if callRoute("a") != 2 || callRoute("b") != 2 {
				panic("route switch target mismatch")
			}
			if err := rm.RollbackRoute("a"); err != nil {
				panic(err)
			}
			if callRoute("a") != 1 {
				panic("route rollback target mismatch")
			}
			if err := rm.SwitchRoute("b", rg1.ID); err != nil {
				panic(err)
			}
			if callRoute("a") != 1 || callRoute("b") != 1 {
				panic("route b switch target mismatch")
			}
			if err := rm.Drain(rg2.ID); err != nil {
				panic(err)
			}
			if err := rm.Retire(rg2.ID); err != nil {
				panic(err)
			}
			fmt.Println("module-route-table-ok")
		}
		if os.Getenv("MYOS_UNLOAD_TEST") != "" {
			lm1 := loaded[0]
			delete(modsByGen, gens[0].ID)
			loaded[0] = nil
			if err := unloadModule(lm1); err != nil {
				panic(err)
			}
			fmt.Println("module-physical-unload-ok")
			if callCurrent() != 2 {
				panic("post-unload generation call failed")
			}
			fmt.Println("hot-gen2-after-unload=2")
		}
		return
	}
	lm := loaded[0]
	entryName := lm.entryName
	entryAddr := lm.entryAddr
	env := &harnessEnv{
		entryName: entryName,
		moduleName: lm.moduleName,
		entryAddr: entryAddr,
		syms:      lm.syms,
		offsets:   lm.offsets,
		gcData:    lm.md.Gcdatamask.ByteData,
	}
	myoscore.RunTests(env)
	fmt.Println("meta-image-ok")
	if os.Getenv("MYOS_UNLOAD_TYPED_TEST") != "" {
		if err := unloadModule(lm); err != nil {
			panic(err)
		}
		fmt.Println("module-typed-unload-ok")
		return
	}
	if os.Getenv("MYOS_UNLOAD_REFUSE_TEST") != "" {
		entry := moduleResultAddr(lm)
		unloadTestSlice = []unsafe.Pointer{unsafe.Pointer(entry)}
		err := unloadModule(lm)
		unloadTestSlice = nil
		if err == nil || !strings.Contains(err.Error(), "references") {
			panic("unload with hidden heap reference must be refused")
		}
		if callAdd(entry, 0, 0) != 1 {
			panic("mod79a unusable after refused unload")
		}
		fmt.Println("module-unload-refused-ok")
		return
	}
	if os.Getenv("MYOS_BENCH") != "" {
		myoscore.RunBench(lm.moduleName, entryName, moduleEntryAddr(lm), callAdd)
	}
}

// resolveModuleDeps builds the candidate list for a module's declared
// dependencies from the already loaded modules and resolves them fail-closed.
func resolveModuleDeps(img myImage, loaded []*loadedModule) (map[string]myoscore.HostExport, []any, []string, error) {
	need := map[string]bool{}
	for _, d := range img.deps {
		need[d.Module] = true
	}
	var cands []myoscore.DepCandidate
	for _, lm := range loaded {
		if lm == nil || lm.md == nil || !need[lm.moduleName] {
			continue
		}
		ex := make(map[string]myoscore.HostExport, len(lm.syms))
		for name, addr := range lm.syms {
			ex[name] = myoscore.HostExport{Addr: addr, ABI: lm.exportABI[name]}
		}
		if os.Getenv("MYOS_LOAD_TRACE") != "" {
			for name, addr := range ex {
				if strings.HasPrefix(name, "myos/") {
					fmt.Fprintf(os.Stderr, "trace: dep candidate %s export %s=%x\n", lm.moduleName, name, addr)
				}
			}
		}
		cands = append(cands, myoscore.DepCandidate{Module: lm.moduleName, Host: lm.host, SHA: lm.imageSHA, Exports: ex, ABI: lm.exportABI, Ref: lm})
	}
	return myoscore.ResolveDeps(img.deps, runtime.GOOS, runtime.GOARCH, cands)
}

func loadModule(path string, exports map[string]hostExport) *loadedModule {
	img := loadImage(path)
	moduleName := img.moduleName
	if moduleName == "" {
		moduleName = img.target
		if i := strings.IndexByte(moduleName, '/'); i > 0 {
			moduleName = moduleName[:i]
		}
	}
	imgHost := img.host
	if imgHost == "" {
		if img.target == "crossos" || img.target == "portable" {
			imgHost = "crossos"
		} else if i := strings.IndexByte(img.target, '/'); i > 0 {
			imgHost = img.target[:i]
		}
	}
	depExports, depRefs, depLines, depErr := resolveModuleDeps(img, loadedModules)
	if depErr != nil {
		panic("dependency: " + depErr.Error())
	}
	imageSHA := ""
	if b, err := os.ReadFile(path); err == nil {
		sum := sha256.Sum256(b)
		imageSHA = fmt.Sprintf("%x", sum)
		fmt.Printf("image-sha256=%x\n", sum)
	}
	md := &moduledata{}
	var pclnData []byte
	var ftabData []functab
	var findFuncData []byte
	if len(img.sections) < 2 || len(img.syms) == 0 {
		panic("image sections/symbols missing")
	}
	text := img.sections[0].data
	data := img.sections[1].data
	var rodata []byte
	if len(img.sections) >= 3 {
		rodata = img.sections[2].data
	}
	textSize := alignUp(uintptr(len(text)), 16)
	dataSize := alignUp(uintptr(len(data)), 16)
	rodataSize := alignUp(uintptr(len(rodata)), 16)
	typeSlotBytes, trampBytes := scratchBudget(img)
	mapSize := textSize + dataSize + rodataSize + typeSlotBytes + trampBytes + 4096
	base, h, err := mapMemory(mapSize, hostTypePtr(reflect.TypeOf(func() int { return 0 })))
	if err != nil {
		panic(err)
	}
	dataBase := base + textSize
	if os.Getenv("MYOS_LOAD_TRACE") != "" {
		fmt.Fprintf(os.Stderr, "trace: module=%s base=%x textSize=%x dataBase=%x mapSize=%x target=%s\n", moduleName, base, textSize, dataBase, mapSize, img.target)
	}
	rodataBase := uintptr(0)
	copy(unsafe.Slice((*byte)(unsafe.Pointer(base)), len(text)), text)
	copy(unsafe.Slice((*byte)(unsafe.Pointer(dataBase)), len(data)), data)
	if len(rodata) > 0 {
		rodataBase = dataBase + dataSize
		copy(unsafe.Slice((*byte)(unsafe.Pointer(rodataBase)), len(rodata)), rodata)
	}
	symAddr := make([]uintptr, len(img.syms))
	for i, s := range img.syms {
		switch s.section {
		case 0:
			symAddr[i] = base + uintptr(s.offset)
		case 1:
			symAddr[i] = dataBase + uintptr(s.offset)
		}
	}
	entryAddr := symAddr[img.entry]
	entryName := img.syms[img.entry].name
	entrySize := img.syms[img.entry].size
	pclnData = append([]byte(nil), img.pclntab...)
	funcnameOff := int(binary.LittleEndian.Uint64(pclnData[32:]))
	cuOff := int(binary.LittleEndian.Uint64(pclnData[40:]))
	filetabOff := int(binary.LittleEndian.Uint64(pclnData[48:]))
	pctabOff := int(binary.LittleEndian.Uint64(pclnData[56:]))
	pclnOff := int(binary.LittleEndian.Uint64(pclnData[64:]))
	pclnIndex := myoscore.BuildPclnIndex(pclnData)
	entryFunc, entryFound := pclnIndex[entryName]
	if !entryFound {
		panic("entry function not found in pclntab: " + entryName)
	}
	entrySizePcln := entryFunc.Size
	fmt.Printf("entry name=%q size=%d text=%d data=%d gofuncOff=%x\n", entryName, entrySizePcln, len(text), len(data), img.gofuncOffset)
	if uint64(entrySizePcln) < entrySize {
		panic("function size too small")
	}
	type fnInfo struct {
		name    string
		offset  uint32
		funcoff uint32
		size    uint32
	}
	var funcs []fnInfo
	maxEnd := uint32(0)
	for _, s := range img.syms {
		if s.section != 0 {
			continue
		}
		pi, ok := pclnIndex[s.name]
		if !ok {
			continue
		}
		fc, sz := pi.Funcoff, pi.Size
		if sz < uint32(s.size) {
			// Assembly stubs that come in through third-party packages (for
			// example golang.org/x/sys/cpu.cpuid, whose object symbol size is
			// padded past the pclntab function size) must not reject the whole
			// module: the pclntab entry is authoritative for the function
			// boundaries, and the larger object size is kept for the module's
			// text range so Maxpc still covers the whole symbol.
			sz = uint32(s.size)
		}
		off := uint32(s.offset)
		binary.LittleEndian.PutUint32(pclnData[pclnOff+int(fc):], off)
		funcs = append(funcs, fnInfo{name: s.name, offset: off, funcoff: fc, size: sz})
		if off+sz > maxEnd {
			maxEnd = off + sz
		}
	}
	if len(funcs) == 0 {
		panic("no functions in image")
	}
	sort.Slice(funcs, func(i, j int) bool { return funcs[i].offset < funcs[j].offset })
	ftabData = make([]functab, 0, len(funcs)+1)
	for _, f := range funcs {
		ftabData = append(ftabData, functab{Entryoff: f.offset, Funcoff: f.funcoff})
	}
	ftabData = append(ftabData, functab{Entryoff: maxEnd, Funcoff: 0})
	binary.LittleEndian.PutUint64(pclnData[8:], uint64(len(funcs)))
	// Build the findfunc bucket table for the module's whole text range (one
	// 20-byte bucket per 4096 bytes, 16 subbuckets of 256 bytes; same scheme
	// as the Go linker's findfunctab). The old single 20-byte table only
	// covered tiny demo modules: with megabytes of text findfunc() indexed
	// outside ftab while unwinding a module stack (fatal "index out of range").
	buildFindFuncData := func(minOff, maxOff uint32) []byte {
		const subBuckets = 16
		const subBucketSize = 256 // abi.FuncTabBucketSize / subBuckets (bucket = 4096)
		const bucketSize = subBucketSize * subBuckets
		const noIdx = int32(0x7fffffff)
		n := int32((maxOff - minOff + subBucketSize - 1) / subBucketSize)
		nBuckets := int((maxOff - minOff + bucketSize - 1) / bucketSize)
		if nBuckets < 1 {
			nBuckets = 1
		}
		indexes := make([]int32, n)
		for i := range indexes {
			indexes[i] = noIdx
		}
		for i := range funcs {
			p := funcs[i].offset
			q := maxOff
			if i+1 < len(funcs) {
				q = funcs[i+1].offset
			}
			if q <= p {
				q = p + 1
			}
			for off := p; off < q; off += subBucketSize {
				k := int32((off - minOff) / subBucketSize)
				if k >= 0 && k < n && indexes[k] > int32(i) {
					indexes[k] = int32(i)
				}
			}
			k := int32((q - 1 - minOff) / subBucketSize)
			if k >= 0 && k < n && indexes[k] > int32(i) {
				indexes[k] = int32(i)
			}
		}
		out := make([]byte, nBuckets*20)
		for b := 0; b < nBuckets; b++ {
			base := indexes[b*subBuckets]
			if base == noIdx {
				base = 0
			}
			binary.LittleEndian.PutUint32(out[b*20:], uint32(base))
			for j := 0; j < subBuckets && b*subBuckets+j < int(n); j++ {
				idx := indexes[b*subBuckets+j]
				v := byte(0)
				if idx != noIdx && idx > base {
					d := idx - base
					if d > 255 {
						d = 255 // scanning forward from an earlier index is still correct
					}
					v = byte(d)
				}
				out[b*20+4+j] = v
			}
		}
		return out
	}
	findFuncData = buildFindFuncData(funcs[0].offset, maxEnd)
	// The scratch area lives after the rodata copy: host-type slots
	// first, then call trampolines (sized from the image, see
	// scratchBudget).
	scratchBase := dataBase + dataSize + rodataSize
	nextTypeSlot := alignUp(scratchBase, 8)
	nextTramp := alignUp(scratchBase+typeSlotBytes, 16)
	trampLimit := nextTramp + trampBytes
	// R_ADDROFF is section-relative in the Go linker (target offset within the
	// types section), and the runtime resolves NameOff/TypeOff as md.Types+off.
	// Compute the module types base before relocations so type descriptors encode
	// offsets the runtime can resolve.
	typeMin := uint64(^uint64(0))
	typeMax := uint64(0)
	for _, s := range img.syms {
		if s.section == 1 && s.kind == 3 && s.size > 0 {
			if uint64(s.offset) < typeMin {
				typeMin = uint64(s.offset)
			}
			if uint64(s.offset+s.size) > typeMax {
				typeMax = uint64(s.offset + s.size)
			}
		}
	}
	typesBase := dataBase
	if typeMax > typeMin {
		typesBase = dataBase + uintptr(typeMin)
	}
	typesLimit := typesBase + uintptr(typeMax-typeMin)
	var typelinks []int32
	for _, s := range img.syms {
		if s.section == 1 && s.kind == 3 && s.size > 0 && strings.HasPrefix(s.name, "type:") && !strings.HasPrefix(s.name, "type:.") {
			typelinks = append(typelinks, int32(uint64(s.offset)-typeMin))
		}
	}
	state := &myoscore.RelocState{
		Base: base, DataBase: dataBase,
		TextSize: uintptr(textSize), DataSize: uintptr(len(data)),
		SymAddr:    symAddr,
		Exports:    exports,
		DepExports: depExports,
		HostSigs:   hostSigs, SigAware: img.sigAware,
		TypesBase: typesBase, TypesLimit: typesLimit,
		HostOS: runtime.GOOS, Crossos: img.goos == "myos",
		NextTypeSlot: nextTypeSlot, NextTramp: nextTramp, TrampLimit: trampLimit,
	}
	state.Syms = make([]myoscore.RelocSymbol, len(img.syms))
	for i, s := range img.syms {
		state.Syms[i] = myoscore.RelocSymbol{Name: s.name, Section: s.section, Offset: s.offset, Size: s.size, Kind: s.kind, ABI: s.abi}
	}
	state.Imports = make([]myoscore.RelocImport, len(img.imports))
	for i, imp := range img.imports {
		state.Imports[i] = myoscore.RelocImport{Name: imp.name, ABI: imp.abi, Sig: imp.sig}
	}
	state.Relocs = make([]myoscore.Reloc, len(img.relocs))
	for i, r := range img.relocs {
		state.Relocs[i] = myoscore.Reloc{Section: r.section, Offset: r.offset, Typ: r.typ, SymIndex: r.symIndex, ImportIdx: r.importIdx, Addend: r.addend}
	}
	if os.Getenv("MYOS_LOAD_TRACE") != "" {
		fmt.Fprintf(os.Stderr, "trace: relocs=%d imports=%d syms=%d typeSlots=%d tramps=%d\n", len(state.Relocs), len(state.Imports), len(state.Syms), len(state.TypeSlots), len(state.Tramps))
	}
	myoscore.Relocate(state)
	if os.Getenv("MYOS_LOAD_TRACE") != "" {
		fmt.Fprintf(os.Stderr, "trace: relocate done typeSlots=%d tramps=%d canon=%d\n", len(state.TypeSlots), len(state.Tramps), len(state.CanonicalOffs))
	}
	canonicalOffs := state.CanonicalOffs
	if os.Getenv("MYOS_LOAD_TRACE") != "" {
		fmt.Fprintln(os.Stderr, "trace: init module types/moduledata")
	}
	modName := entryName[:strings.LastIndex(entryName, ".")]
	pluginPath := "myos/module/" + strings.TrimPrefix(modName, "myos/")
	var moduleItabLinks []*itab
	for i, s := range img.syms {
		if s.section == 1 && strings.HasPrefix(s.name, "go:itab.") {
			moduleItabLinks = append(moduleItabLinks, (*itab)(unsafe.Pointer(symAddr[i])))
		}
	}
	myoscore.BuildModuleData(md, myoscore.ModuleDataInput{
		PclnData: pclnData, FtabData: ftabData, FindFuncData: findFuncData,
		FuncnameOff: funcnameOff, CuOff: cuOff, FiletabOff: filetabOff, PctabOff: pctabOff, PclnOff: pclnOff,
		GofuncOffset: img.gofuncOffset,
		Rodata:       rodataBase,
		Base:         base, DataBase: dataBase, TextSize: uintptr(textSize), DataSize: uintptr(len(data)),
		Minpc: base + uintptr(funcs[0].offset), Maxpc: base + uintptr(maxEnd),
		TypesBase: typesBase, TypesEnd: typesLimit, Typelinks: typelinks,
		TypeDescLen: uintptr(img.typeDescLen), ItabOffset: uintptr(img.itabOffset), ItabSize: uintptr(img.itabSize),
		CanonicalOffs: canonicalOffs, GcDataMask: buildDataGCMask(img, len(data)),
		ItabLinks: moduleItabLinks, PluginPath: pluginPath, ModuleName: modName,
	})
	if os.Getenv("MYOS_LOAD_TRACE") != "" {
		fmt.Fprintln(os.Stderr, "trace: moduledata built")
	}
	myoscore.PatchCanonicalTypeRefs(state, unsafe.Pointer(md), typeMin)
	if os.Getenv("MYOS_LOAD_TRACE") != "" {
		fmt.Fprintln(os.Stderr, "trace: canonical type refs patched")
	}
	myoscore.PatchCanonicalItabRefs(state, unsafe.Pointer(md))
	if os.Getenv("MYOS_LOAD_TRACE") != "" {
		fmt.Fprintln(os.Stderr, "trace: canonical itab refs patched")
	}
	// Run every module package init task in dependency order before the entry point.
	{
		initSyms := make([]myoscore.InitSymbol, len(img.syms))
		for i, s := range img.syms {
			initSyms[i] = myoscore.InitSymbol{Name: s.name, Section: s.section, Offset: s.offset, Size: s.size}
		}
		initRelocs := make([]myoscore.InitReloc, len(img.relocs))
		for i, r := range img.relocs {
			initRelocs[i] = myoscore.InitReloc{Section: r.section, Offset: r.offset, Typ: r.typ, SymIndex: r.symIndex}
		}
		total := 0
		order := myoscore.InitTaskOrder(initSyms, initRelocs)
		if os.Getenv("MYOS_LOAD_TRACE") != "" {
			fmt.Fprintln(os.Stderr, "trace: init tasks", len(order))
		}
		for k, ti := range order {
			p := unsafe.Pointer(symAddr[ti])
			nfns := *(*uint32)(unsafe.Add(p, 4))
			if nfns == 0 {
				continue
			}
			if os.Getenv("MYOS_LOAD_TRACE") != "" {
				fmt.Fprintln(os.Stderr, "trace: init", k, "/", len(order), initSyms[ti].Name, nfns)
			}
			runtime.MyOSRunInitTask(p)
			total += int(nfns)
		}
		if total > 0 {
			fmt.Printf("module-init-task=%d\n", total)
		}
	}
	symByName := make(map[string]uintptr, len(img.syms))
	symOffsets := make(map[string]uint64, len(img.syms))
	exportABI := make(map[string]uint32, len(img.syms))
	for i, s := range img.syms {
		if _, ok := symByName[s.name]; !ok {
			symByName[s.name] = symAddr[i]
			symOffsets[s.name] = s.offset
			exportABI[s.name] = s.abi
		}
	}
	var scanSkips []uintptr
	addBacking := func(ptr unsafe.Pointer, n int, elem uintptr) {
		if n > 0 && ptr != nil {
			lo := uintptr(ptr)
			scanSkips = append(scanSkips, lo, lo+uintptr(n)*elem)
		}
	}
	if len(img.syms) > 0 {
		addBacking(unsafe.Pointer(&img.syms[0]), cap(img.syms), unsafe.Sizeof(img.syms[0]))
	}
	if len(img.relocs) > 0 {
		addBacking(unsafe.Pointer(&img.relocs[0]), cap(img.relocs), unsafe.Sizeof(img.relocs[0]))
	}
	if len(img.imports) > 0 {
		addBacking(unsafe.Pointer(&img.imports[0]), cap(img.imports), unsafe.Sizeof(img.imports[0]))
	}
	if len(img.sections) > 0 {
		addBacking(unsafe.Pointer(&img.sections[0]), cap(img.sections), unsafe.Sizeof(img.sections[0]))
	}
	if len(symAddr) > 0 {
		addBacking(unsafe.Pointer(&symAddr[0]), cap(symAddr), unsafe.Sizeof(symAddr[0]))
	}
	if state != nil {
		addBacking(unsafe.Pointer(state), 1, unsafe.Sizeof(*state))
	}
	if len(moduleItabLinks) > 0 {
		addBacking(unsafe.Pointer(&moduleItabLinks[0]), cap(moduleItabLinks), unsafe.Sizeof(moduleItabLinks[0]))
	}
	lm := &loadedModule{
		md:           md,
		entryName:    entryName,
		entryAddr:    entryAddr,
		syms:         symByName,
		offsets:      symOffsets,
		target:       img.target,
		path:         path,
		moduleName:   moduleName,
		host:         imgHost,
		imageSHA:     imageSHA,
		exportABI:    exportABI,
		depRefs:      depRefs,
		depLines:     depLines,
		pclnData:     pclnData,
		ftabData:     ftabData,
		findFuncData: findFuncData,
		scanSkips:    scanSkips,
		base:         base,
		mapSize:      mapSize,
		mapHandle:    uintptr(h),
	}
	// Scrub module addresses from loader buffers that become garbage once
	// loadModule returns. Their heap slots are reused for later allocations,
	// and a stale module address in a reused object's padding would make the
	// conservative unload heap scan refuse a clean module.
	for i := range symAddr {
		symAddr[i] = 0
	}
	for i := range moduleItabLinks {
		moduleItabLinks[i] = nil
	}
	if state != nil {
		state.Base = 0
		state.DataBase = 0
		state.TypesBase = 0
		state.TypesLimit = 0
		state.NextTypeSlot = 0
		state.NextTramp = 0
		state.SymAddr = nil
		clear(state.Tramps)
		clear(state.TypeSlots)
		clear(state.CanonicalOffs)
	}
	return lm
}

var unmapViewOfFileProc = syscall.NewLazyDLL("kernel32.dll").NewProc("UnmapViewOfFile")

func rebuildSymTables(path string, base uintptr) (map[string]uintptr, map[string]uint64) {
	img := loadImage(path)
	textSize := alignUp(uintptr(len(img.sections[0].data)), 16)
	dataBase := base + uintptr(textSize)
	syms := make(map[string]uintptr, len(img.syms))
	offs := make(map[string]uint64, len(img.syms))
	for _, s := range img.syms {
		if _, ok := syms[s.name]; ok {
			continue
		}
		switch s.section {
		case 0:
			syms[s.name] = base + uintptr(s.offset)
		case 1:
			syms[s.name] = dataBase + uintptr(s.offset)
		}
		offs[s.name] = s.offset
	}
	return syms, offs
}

func unloadModule(lm *loadedModule) error {
	if lm == nil || lm.md == nil {
		return fmt.Errorf("nil module")
	}
	md := lm.md
	json.MyOSPurgeModuleCaches(md.Types, md.Etypes)
	jsonv2.MyOSPurgeModuleCaches(md.Types, md.Etypes)
	reflect.MyOSPurgeModuleCaches(md.Types, md.Etypes)
	base := lm.base
	size := lm.mapSize
	mapHandle := lm.mapHandle
	entryAddr := lm.entryAddr
	path := lm.path
	// Deregister database/sql drivers owned by this module before the scan: the
	// host's global driver registry holds an interface value whose itab/data
	// point into the module mapping (e.g. the old all-in-one WeCronGo module
	// registered the "sqlite" driver; the platform module registers
	// "wecronsqlite"). Restored below if the unload is refused.
	removedDrivers := sql.MyOSRemoveDriversInRange(base, base+size)
	tok := runtime.MyOSPrepareModuleUnload(unsafe.Pointer(md))
	skips := append([]uintptr(nil), lm.scanSkips...)
	if lo, hi := myoscore.ModuleItabLinkRange(lm.md); hi > lo {
		skips = append(skips, lo, hi)
	}
	addSkipBytes := func(b []byte) {
		if len(b) > 0 {
			lo := uintptr(unsafe.Pointer(&b[0]))
			skips = append(skips, lo, lo+uintptr(cap(b)))
		}
	}
	addSkipBytes(lm.pclnData)
	addSkipBytes(lm.findFuncData)
	if len(removedDrivers) > 0 {
		lo := uintptr(unsafe.Pointer(&removedDrivers[0]))
		skips = append(skips, lo, lo+uintptr(cap(removedDrivers))*unsafe.Sizeof(removedDrivers[0]))
	}
	if len(lm.ftabData) > 0 {
		lo := uintptr(unsafe.Pointer(&lm.ftabData[0]))
		skips = append(skips, lo, lo+uintptr(cap(lm.ftabData))*unsafe.Sizeof(lm.ftabData[0]))
	}
	// Drop loader-held references before scanning the host heap, but keep lm
	// in loadedModules: the GC must keep the module's moduledata alive while
	// the runtime chain is unlinked (firstmoduledata.next is not a reliable GC
	// root across the unlink/relink window). With lm's address fields cleared
	// the loader contributes no references to the scanned module.
	lm.md = nil
	lm.entryAddr = 0
	lm.base = 0
	lm.mapSize = 0
	lm.mapHandle = 0
	lm.syms = nil
	lm.offsets = nil
	// pclnData / ftabData / findFuncData are heap copies owned by the loader and
	// must stay referenced while the unload is undecided: the runtime's findfunc
	// reads them through the module's ftab/findfunctab (moduledata.Findfunctab
	// is a uintptr, so the GC does not keep that buffer alive through md; a
	// refused unload + debug.FreeOSMemory would free it and the next stack
	// growth/traceback of module code dies with "fatal error: index out of
	// range" in findfunc). Only the mapped image slice (mem) points into the
	// mapping and is dropped for the reference scan.
	mem := lm.mem
	lm.mem = nil
	runtime.GC()
	runtime.GC()
	debug.FreeOSMemory()
	restore := func() {
		sql.MyOSRestoreDrivers(removedDrivers)
	}
	refMask, _ := runtime.MyOSModuleRefs(unsafe.Pointer(md), base, size, skips, false, nil)
	// Windows Go callbacks registered by the module (e.g. modernc.org/libc's
	// init registers ThreadProc via windows.NewCallback) live in the host's
	// runtime callback table (cbs.index key.fn / cbs.ctxt[].fn) and cannot be
	// unregistered through the syscall API. Drop them for this unload: the
	// index entry is removed and the ctxt slot's function is replaced with a
	// host stub, so a later OS call can never jump into the unmapped module.
	// cbOut records (fn, cdecl, idx) triples for restore if refused.
	cbOut := make([]uintptr, 3*64)
	cbLo := uintptr(unsafe.Pointer(&cbOut[0]))
	cbSkip := []uintptr{cbLo, cbLo + uintptr(len(cbOut))*unsafe.Sizeof(cbOut[0])}
	droppedCb := 0
	if refMask != 0 {
		if n := runtime.MyOSDropCallbacksInRange(base, base+size, cbOut); n > 0 {
			droppedCb = n
			skips = append(skips, cbSkip...)
			refMask, _ = runtime.MyOSModuleRefs(unsafe.Pointer(md), base, size, skips, false, nil)
		}
	}
	clearedWords := 0
	var clearScratch []uintptr
	if refMask != 0 && refMask&(1|2|4) == 0 && refMask&8 != 0 {
		// Only the host's own data/bss hold pointers into the module: runtime
		// scratch fields (m.morebuf of the thread that ran the module init) and
		// stale host globals set during the module's load-time init. Clear them
		// so the mapping can be released; restored below if anything else shows
		// up in the same scan.
		clearScratch = make([]uintptr, 512)
		lo := uintptr(unsafe.Pointer(&clearScratch[0]))
		skips = append(skips, lo, lo+uintptr(len(clearScratch))*unsafe.Sizeof(clearScratch[0]))
		refMask, clearedWords = runtime.MyOSModuleRefs(unsafe.Pointer(md), base, size, skips, true, clearScratch)
	}
	if refMask != 0 {
		for i := 0; i < clearedWords; i++ {
			addr := clearScratch[2*i]
			old := clearScratch[2*i+1]
			*(*uintptr)(unsafe.Pointer(addr)) = old
		}
		if droppedCb > 0 {
			runtime.MyOSRestoreCallbacks(cbOut, droppedCb)
		}
		restore()
		runtime.MyOSRestoreModuleUnload(tok)
		lm.md = md
		lm.entryAddr = entryAddr
		lm.base = base
		lm.mapSize = size
		lm.mapHandle = mapHandle
		lm.mem = mem
		lm.syms, lm.offsets = rebuildSymTables(path, base)
		return fmt.Errorf("module still has references (goroutine, heap, or globals)")
	}
	for i, x := range loadedModules {
		if x == lm {
			copy(loadedModules[i:], loadedModules[i+1:])
			loadedModules[len(loadedModules)-1] = nil
			loadedModules = loadedModules[:len(loadedModules)-1]
			break
		}
	}
	// Commit: the removed drivers stay deregistered and the cleared host data
	// words stay zero; both pointed into the mapping that is about to be
	// unmapped.
	runtime.MyOSUnregisterModule(unsafe.Pointer(md))
	runtime.MyOSDiscardModuleUnload(tok)
	if base != 0 {
		r, _, err := unmapViewOfFileProc.Call(base)
		if mapHandle != 0 {
			_ = syscall.CloseHandle(syscall.Handle(mapHandle))
		}
		if r == 0 {
			return err
		}
	}
	return nil
}
