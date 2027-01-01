// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package ld

import (
	"bytes"
	"cmd/internal/goobj"
	"cmd/internal/objabi"
	"cmd/link/internal/loader"
	"internal/abi"
	gobuildinfo "debug/buildinfo"
	"debug/elf"
	"debug/pe"
	"encoding/binary"
	"flag"
	"fmt"
	"internal/buildcfg"
	"io"
	"os"
	"runtime"
	"sort"
	"strings"
)

var (
	flagMyOSOut        = flag.String("myosout", "", "write MyOS module image to `file`")
	flagMyOSModuleObjs = flag.String("myosmoduleobjs", "", "comma-separated module object files for -myosout")
	flagMyOSEntry      = flag.String("myosentry", "", "entry symbol for -myosout")
	flagMyOSTarget     = flag.String("myostarget", "crossos", "target for -myosout (crossos or <os>/<arch>)")
	flagMyOSHost       = flag.String("myoshost", "", "host for -myosout: crossos|windows|linux|darwin (default inferred)")
	flagMyOSAbi        = flag.String("myosabi", "", "ABI mode for -myosout: canonical|native (default inferred from GOOS)")
	flagMyOSModuleLink = flag.Bool("myosmodulelink", false, "module link mode: unresolved symbols are imports (crossos image from contract stubs)")
	flagMyOSImportSigs = flag.String("myosimportsigs", "", "crossos import signature table (name|sig|abi1) for module link mode")
	flagMyOSModName    = flag.String("myosmodname", "", "module name for -myosout (default: package path of the entry symbol)")
	flagMyOSDeps       = flag.String("myosdeps", "", "module dependencies for -myosout: comma-separated module|host|sha (host default crossos, sha optional)")
)

// myosWriteImage lets the linker emit the module .myx container from the same
// link that produced the pclntab/rodata, instead of requiring a separate
// myosimage2 pass. Module text/data/relocs still come from the original module
// object files; import type-signature identities come from the linked loader.

// myosGCAddType appends the pointer positions of Go type typ at byte offset
// off in the module data section to the GC bitmap (setWord takes a byte offset
// inside the data section). It mirrors the linker's GCProg.AddType, which is
// how the runtime's gcdata bitmap for the ordinary data section is built.
func myosGCAddType(ctxt *Link, typ loader.Sym, off int64, setWord func(int64)) {
	ldr := ctxt.loader
	typData := ldr.Data(typ)
	ptrdata := decodetypePtrdata(ctxt.Arch, typData)
	if ptrdata == 0 {
		return
	}
	ptrSize := int64(ctxt.Arch.PtrSize)
	switch decodetypeKind(ctxt.Arch, typData) {
	default:
		mask := decodetypeGcmask(ctxt, typ)
		for i := int64(0); i < ptrdata/ptrSize; i++ {
			if (mask[i/8]>>uint(i%8))&1 != 0 {
				setWord(off + i*ptrSize)
			}
		}
	case abi.Array:
		elem := decodetypeArrayElem(ctxt, ctxt.Arch, typ)
		n := decodetypeArrayLen(ldr, ctxt.Arch, typ)
		elemSize := decodetypeSize(ctxt.Arch, ldr.Data(elem))
		if elemSize <= 0 {
			return
		}
		// Large arrays of pointer-free elements are the common case; only
		// recurse when the element itself has pointers.
		if decodetypePtrdata(ctxt.Arch, ldr.Data(elem)) == 0 {
			return
		}
		for i := int64(0); i < n; i++ {
			myosGCAddType(ctxt, elem, off+i*elemSize, setWord)
		}
	case abi.Struct:
		nField := decodetypeStructFieldCount(ldr, ctxt.Arch, typ)
		for i := 0; i < nField; i++ {
			fTyp := decodetypeStructFieldType(ctxt, ctxt.Arch, typ, i)
			if decodetypePtrdata(ctxt.Arch, ldr.Data(fTyp)) == 0 {
				continue
			}
			fOff := decodetypeStructFieldOffset(ldr, ctxt.Arch, typ, i)
			myosGCAddType(ctxt, fTyp, off+fOff, setWord)
		}
	}
}

func myosWriteImage(ctxt *Link) {
	if *flagMyOSOut == "" {
		return
	}
	// Crossos import signatures: in module link mode the stdlib/runtime symbols
	// are unresolved (contract stubs have no definitions), so their Go type
	// signatures come from the three-host manifest intersection instead of the
	// linked loader. The signature strings are the host manifests' own strings,
	// so the loader ABI check compares like for like.
	type sigEntry struct {
		sig string
		abi uint32
	}
	importSigs := map[string]sigEntry{}
	if p := *flagMyOSImportSigs; p != "" {
		b, err := os.ReadFile(p)
		if err != nil {
			Exitf("myosimportsigs: %v", err)
		}
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			parts := strings.SplitN(line, "|", 3)
			if len(parts) != 3 {
				continue
			}
			var abi uint32
			if parts[2] == "1" {
				abi = 1
			}
			importSigs[parts[0]] = sigEntry{sig: parts[1], abi: abi}
		}
	}
	lookup := func(name string) (string, uint32) {
		s1 := ctxt.loader.Lookup(name, 1)
		s0 := ctxt.loader.Lookup(name, 0)
		sig := ""
		if s1 != 0 {
			if gt := ctxt.loader.SymGoType(s1); gt != 0 {
				sig = ctxt.loader.SymName(gt)
			}
		}
		if sig == "" && s0 != 0 {
			if gt := ctxt.loader.SymGoType(s0); gt != 0 {
				sig = ctxt.loader.SymName(gt)
			}
		}
		abi := uint32(0)
		if s1 != 0 && name != "runtime.morestack" && name != "runtime.morestack_noctxt" {
			abi = 1
		}
		if e, ok := importSigs[name]; ok {
			if sig == "" {
				sig = e.sig
			}
			if abi == 0 && e.abi == 1 && name != "runtime.morestack" && name != "runtime.morestack_noctxt" {
				abi = 1
			}
		}
		return sig, abi
	}
	var objs []string
	for _, p := range strings.Split(*flagMyOSModuleObjs, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			objs = append(objs, p)
		}
	}
	target := *flagMyOSTarget
	host := *flagMyOSHost
	if host == "" {
		if target == "crossos" || target == "portable" {
			host = "crossos"
		} else if i := strings.IndexByte(target, '/'); i > 0 {
			host = target[:i]
		}
	}
	abi := *flagMyOSAbi
	if abi == "" {
		if buildcfg.GOOS == "myos" {
			abi = "canonical"
		} else {
			abi = "native"
		}
	}
	var deps []myosImgDep
	if d := strings.TrimSpace(*flagMyOSDeps); d != "" {
		for _, item := range strings.Split(d, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			parts := strings.Split(item, "|")
			dep := myosImgDep{Module: strings.TrimSpace(parts[0]), Host: "crossos"}
			if len(parts) > 1 && strings.TrimSpace(parts[1]) != "" {
				dep.Host = strings.TrimSpace(parts[1])
			}
			if len(parts) > 2 {
				dep.SHA = strings.TrimSpace(parts[2])
			}
			deps = append(deps, dep)
		}
	}
	res, err := myosBuildImage(myosImgOptions{
		Objects:     objs,
		Entry:       *flagMyOSEntry,
		Target:      target,
		Host:        host,
		AbiMode:     abi,
		Goos:        buildcfg.GOOS,
		ModuleName:  *flagMyOSModName,
		Deps:        deps,
		MetadataExe: *flagOutfile,
		Lookup:      lookup,
		GCTypeBits: func(name string, size int, off int64, setWord func(int64)) bool {
			ls := ctxt.loader.Lookup(name, 0)
			var typ loader.Sym
			if ls != 0 {
				typ = ctxt.loader.SymGoType(ls)
			}
			if typ == 0 {
				return false
			}
			myosGCAddType(ctxt, typ, off, setWord)
			return true
		},
	})
	if err != nil {
		Exitf("myosout: %v", err)
	}
	if err := os.WriteFile(*flagMyOSOut, res.Data, 0644); err != nil {
		Exitf("myosout write: %v", err)
	}
}

// myosImgDep is one declared module dependency written to image record 16.
type myosImgDep struct {
	Module string
	Host   string
	SHA    string
}

// myosImgOptions controls direct .myx image construction from module object files.
type myosImgOptions struct {
	Objects     []string
	Entry       string
	Target      string
	Host        string
	AbiMode     string
	Goos        string
	ModuleName  string
	Deps        []myosImgDep
	MetadataExe string
	// Lookup returns the compiler type-signature identity and ABI version for
	// an imported symbol. It may be nil for legacy images without signatures.
	Lookup func(name string) (sig string, abi uint32)
	// GCTypeBits, when set, computes the pointer word offsets of a module data
	// symbol from its Go type (called by the linker's -myosout mode to emit the
	// precise data-section GC bitmap, image record 17). It returns false when
	// the symbol has no type information, in which case the builder marks all
	// words of the symbol as pointers.
	GCTypeBits func(name string, size int, off int64, setWord func(int64)) bool
}

// myosImgResult is the generated image plus its record counts.
type myosImgResult struct {
	Data    []byte
	Symbols int
	Imports int
	Relocs  int
	Entry   int
	Text    int
	DataLen int
}

// myosBuildImage constructs a MYXP v1 module image. It is shared by the standalone
// myosimage2 tool and the patched linker's -myosout mode so both produce the
// same container.
func myosBuildImage(opts myosImgOptions) (res myosImgResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("myosimg: %v", r)
		}
	}()
	entryName := opts.Entry
	target := opts.Target
	if target == "" {
		target = "crossos"
	}
	host := opts.Host
	if host == "" {
		if target == "crossos" || target == "portable" {
			host = "crossos"
		} else if i := strings.IndexByte(target, '/'); i > 0 {
			host = target[:i]
		}
	}
	abiMode := opts.AbiMode
	if abiMode == "" {
		if target == "crossos" || target == "portable" {
			abiMode = "canonical"
		} else {
			abiMode = "native"
		}
	}
	goos := opts.Goos
	metadataExe := opts.MetadataExe
	type objCtx struct {
		r      *goobj.Reader
		refs   map[goobj.SymRef]string
		imgMap map[int]int
	}
	var objs []*objCtx
	for _, path := range opts.Objects {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			panic(err)
		}
		objsData, err := myosImgExtractObjects(b)
		if err != nil {
			panic(err)
		}
		for _, obj := range objsData {
			r := goobj.NewReaderFromBytes(obj, true)
			if r == nil {
				panic("cannot read Go object: " + path)
			}
			refs := make(map[goobj.SymRef]string)
			for i := 0; i < r.NRefName(); i++ {
				rn := r.RefName(i)
				refs[rn.Sym()] = rn.Name(r)
			}
			objs = append(objs, &objCtx{r: r, refs: refs})
		}
	}
	type symInfo struct {
		name      string
		section   int
		offset    int
		size      int
		kind      int
		abi       int
		objIdx    int
		origIndex int
		relocs    []goobj.Reloc
		raw       []byte
	}
	var syms []symInfo
	// Crossos module images are assembled directly from the module's own object
	// files, so each object carries its own copy of the Dupok symbols it uses
	// (unnamed types such as func signatures, itabs, namedata, equality/hash
	// helpers). The ordinary linker merges same-named Dupok symbols; here only
	// the first copy is emitted and later objects' references are redirected to
	// it. Two copies of one type descriptor break the runtime's pointer-based
	// type identity in itabInit (interface method signatures would not match).
	canonSym := make(map[string]int)
	for oi, oc := range objs {
		r := oc.r
		oc.imgMap = make(map[int]int)
		nalldef := r.NSym() + r.NHashed64def() + r.NHasheddef() + r.NNonpkgdef()
		for i := 0; i < nalldef; i++ {
			s := r.Sym(uint32(i))
			kind := objabi.SymKind(s.Type())
			isText := kind == objabi.STEXT
			isData := kind == objabi.SRODATA || kind == objabi.SNOPTRDATA || kind == objabi.SDATA ||
				kind == objabi.SBSS || kind == objabi.SNOPTRBSS
			if !isText && !isData {
				continue
			}
			name := s.Name(r)
			if name == "" {
				continue
			}
			// Duplicate definitions: the image is assembled straight from the
			// module's object files, so Dupok symbols appear in every object
			// that uses them (type descriptors, itabs, unnamed types, generic
			// shape stencils and the closures inside them). The ordinary linker
			// merges same-named Dupok symbols. Emit only the first copy and
			// redirect later objects' references to it: two copies of a type
			// descriptor break the runtime's pointer-based type identity
			// (itabInit typeeq), and emitting a second copy of a generic or
			// closure function whose text differs from the copy the pclntab was
			// built for corrupts stack unwinding (fatal "unknown caller pc").
			// TEXT is deduplicated per (name, ABI) - ABI0 wrappers and
			// ABIInternal bodies legitimately share a name; data only for the
			// Dupok type/itab symbols.
			dupName := false
			dupKey := name
			if isText {
				dupKey = name + "\x00" + fmt.Sprint(int(s.ABI()))
				dupName = true
			} else {
				dupName = strings.HasPrefix(name, "type:") || strings.HasPrefix(name, "go:itab.")
			}
			if dupName {
				if canonical, ok := canonSym[dupKey]; ok {
					if os.Getenv("MYOS_IMG_DEBUG") != "" {
						fmt.Fprintf(os.Stderr, "myosimage: duplicate symbol %q (obj %d, first image idx %d)\n", name, oi, canonical)
					}
					oc.imgMap[i] = canonical
					continue
				}
			}
			sec := 1
			if isText {
				sec = 0
			}
			si := len(syms)
			oc.imgMap[i] = si
			if dupName {
				canonSym[dupKey] = si
			}
			relocs := make([]goobj.Reloc, r.NReloc(uint32(i)))
			copy(relocs, r.Relocs(uint32(i)))
			size := int(s.Siz())
			raw := append([]byte(nil), r.Data(uint32(i))...)
			if !isText && strings.HasPrefix(name, "type:.namedata") {
				size += 8
			}
			syms = append(syms, symInfo{name: name, section: sec, size: size,
				kind: int(kind), abi: int(s.ABI()), objIdx: oi, origIndex: i, relocs: relocs, raw: raw})
		}
	}
	// Text section: collection order, 16-byte aligned.
	var text, data []byte
	for i := range syms {
		if syms[i].section != 0 {
			continue
		}
		text = append(text, make([]byte, myosImgAlignUp(len(text), 16)-len(text))...)
		syms[i].offset = len(text)
		text = append(text, syms[i].raw...)
	}
	// Data section uses the Go 1.27 contiguous types layout so the 1.27
	// runtime can scan it directly:
	//   offset 0: 8-byte types header (a synthetic SRODATA symbol so the
	//             symbol-derived types base equals the data base)
	//   then:     typelink descriptors, sorted by type string
	//   then:     itab symbols, contiguous (walked by itab.Size())
	//   then:     every remaining data symbol in collection order.
	// Go 1.27 moduleTypelinks scans md.types+PtrSize..md.types+typedesclen by
	// DescriptorSize, addModuleItabs scans md.types+itaboffset..+itabsize, and
	// resolveNameOff/resolveTypeOff require descriptors inside md.types..md.etypes.
	// Go 1.26 loaders derive typeMin/typelinks from the symbol table, which this
	// layout also satisfies (the header makes typeMin zero).
	// First occurrence per symbol name (the original linear scan picked the
	// first match); a map keeps typeKey O(1) instead of O(len(syms)).
	typeNameIdx := make(map[string]int, len(syms))
	for j := range syms {
		nm := syms[j].name
		if _, ok := typeNameIdx[nm]; !ok {
			typeNameIdx[nm] = j
		}
	}
	typeKey := func(si int) string {
		s := &syms[si]
		if len(s.raw) < 48 {
			return s.name
		}
		oc := objs[s.objIdx]
		var target string
		for _, rel := range s.relocs {
			if rel.Off() == 40 { // abi.Type.Str (nameOff)
				target = myosImgRefNameWithRefs(oc.r, rel.Sym(), oc.refs)
				break
			}
		}
		name := ""
		if target != "" {
			if j, ok := typeNameIdx[target]; ok {
				nb := syms[j].raw
				if len(nb) >= 2 {
					x, n := binary.Uvarint(nb[1:])
					if n > 0 && 1+n+int(x) <= len(nb) {
						name = string(nb[1+n : 1+n+int(x)])
					}
				}
			}
		}
		if name == "" {
			return s.name
		}
		if s.raw[20]&2 != 0 && len(name) > 0 { // TFlagExtraStar
			name = name[1:]
		}
		return name
	}
	var typeLinks, itabs, rest []int
	for i := range syms {
		if syms[i].section != 1 {
			continue
		}
		switch {
		case strings.HasPrefix(syms[i].name, "go:itab."):
			itabs = append(itabs, i)
		case strings.HasPrefix(syms[i].name, "type:") && !strings.HasPrefix(syms[i].name, "type:.") &&
			syms[i].kind == int(objabi.SRODATA) && syms[i].size > 0:
			typeLinks = append(typeLinks, i)
		default:
			rest = append(rest, i)
		}
	}
	// Sort typelinks by decoded type string (the linker's decodetypeStr key);
	// insertion sort keeps ties in collection order.
	keys := make([]string, len(typeLinks))
	for i, idx := range typeLinks {
		keys[i] = typeKey(idx)
	}
	// Stable sort by decoded type string (the linker's decodetypeStr key);
	// ties keep collection order. sort.SliceStable instead of an O(n^2)
	// insertion sort: MinIO has tens of thousands of types.
	{
		order := make([]int, len(typeLinks))
		for i := range order {
			order[i] = i
		}
		sort.SliceStable(order, func(i, j int) bool { return keys[order[i]] < keys[order[j]] })
		sortedLinks := make([]int, len(typeLinks))
		sortedKeys := make([]string, len(keys))
		for i, o := range order {
			sortedLinks[i] = typeLinks[o]
			sortedKeys[i] = keys[o]
		}
		typeLinks = sortedLinks
		keys = sortedKeys
	}
	headIdx := len(syms)
	syms = append(syms, symInfo{name: "myos/types.head", section: 1, size: 8,
		kind: int(objabi.SRODATA), raw: make([]byte, 8)})
	writeData := func(idx int) {
		data = append(data, make([]byte, myosImgAlignUp(len(data), 8)-len(data))...)
		syms[idx].offset = len(data)
		if strings.HasPrefix(syms[idx].name, "type:.namedata") {
			data = append(data, make([]byte, 8)...)
		}
		data = append(data, syms[idx].raw...)
		if n := syms[idx].size - len(syms[idx].raw); n > 0 {
			data = append(data, make([]byte, n)...)
		}
	}
	writeData(headIdx)
	for _, idx := range typeLinks {
		writeData(idx)
	}
	typeDescLen := len(data)
	itabOffset := 0
	for _, idx := range itabs {
		if itabOffset == 0 {
			itabOffset = myosImgAlignUp(len(data), 8)
		}
		writeData(idx)
	}
	itabSize := 0
	if itabOffset != 0 {
		itabSize = len(data) - itabOffset
	}
	for _, idx := range rest {
		writeData(idx)
	}
	// Precise GC pointer bitmap for the module data section. The host loader
	// used to mark every word of every SDATA symbol as a pointer, which is a
	// false pointer for mixed structs/arrays (e.g. modernc SQLite tables): the
	// GC then reported "found bad pointer in Go heap" while scanning module
	// data (seen when unloading the old all-in-one WeCronGo module). Compute
	// the bitmap from the real Go types of the data symbols, the same way the
	// linker's GCProg builds the runtime gcdata bitmap.
	var dataGCMask []byte
	if opts.GCTypeBits != nil {
		words := len(data) / 8
		dataGCMask = make([]byte, (words+7)/8)
		setWord := func(byteOff int64) {
			if byteOff < 0 {
				return
			}
			w := byteOff / 8
			if w < int64(words) {
				dataGCMask[w/8] |= 1 << (uint(w) % 8)
			}
		}
		for i := range syms {
			s := &syms[i]
			if s.section != 1 || s.size <= 0 {
				continue
			}
			k := objabi.SymKind(s.kind)
			if k != objabi.SDATA && k != objabi.SDATAFIPS && k != objabi.SBSS {
				continue
			}
			if !opts.GCTypeBits(s.name, s.size, int64(s.offset), setWord) {
				// No Go type information (assembly-defined data): keep the
				// conservative all-words fallback for this symbol.
				for off := int64(0); off < int64(s.size); off += 8 {
					setWord(int64(s.offset) + off)
				}
			}
		}
	}
	byName := make(map[string]int, len(syms))
	byNameABI := make(map[string]int, len(syms))
	for i := range syms {
		if _, ok := byName[syms[i].name]; !ok {
			byName[syms[i].name] = i
		}
		// Assembly support: the same name can exist with ABI 0 (asm body or
		// ABI0 wrapper) and ABI 1 (Go body or ABIInternal wrapper). Relocation
		// targets carry the referenced ABI, so resolve (name, ABI) first.
		k := syms[i].name + "\x00" + fmt.Sprint(syms[i].abi)
		if _, ok := byNameABI[k]; !ok {
			byNameABI[k] = i
		}
	}
	entryIndex := -1
	for i := range syms {
		if syms[i].name == entryName {
			entryIndex = i
			break
		}
	}
	if entryIndex < 0 {
		panic("entry symbol not found: " + entryName)
	}
	imports := make([]string, 0)
	importSig := make([]string, 0)
	importABI := make([]uint32, 0)
	importIndex := make(map[string]int)
	type relInfo struct {
		section   int
		offset    int
		typ       int
		symIndex  int
		importIdx int
		addend    int64
	}
	var rels []relInfo
	for i := range syms {
		oc := objs[syms[i].objIdx]
		r := oc.r
		for _, rel := range syms[i].relocs {
			sr := rel.Sym()
			targetName := myosImgRefNameWithRefs(r, sr, oc.refs)
			targetABI := myosImgRefABI(r, sr)
			if rel.Type() == uint16(objabi.R_TLS_LE) {
				// The TLS g-load placeholder carries no symbol; record it as an
				// import marker (the loader patches the instruction sequence).
				targetName = "runtime.tlsg"
			}
			symIdx := -1
			impIdx := -1
			if idx, ok := myosImgResolveSymIdx(r, sr); ok {
				if si, ok := oc.imgMap[idx]; ok {
					symIdx = si
				}
			}
			if symIdx < 0 && rel.Type() != uint16(objabi.R_TLS_LE) {
				if si, ok := byNameABI[targetName+"\x00"+fmt.Sprint(targetABI)]; ok {
					symIdx = si
				}
			}
			if symIdx < 0 && rel.Type() != uint16(objabi.R_TLS_LE) {
				if si, ok := byName[targetName]; ok {
					symIdx = si
				}
			}
			if symIdx < 0 {
				var ok bool
				// Import records are keyed by (name, ABI): module assembly calls
				// host functions through their ABI0 symbol (stack arguments)
				// while Go code calls the ABIInternal entry, so both variants
				// must be recorded separately and bound to matching host
				// exports (the host manifest carries ABI0 wrappers).
				impKey := targetName + "\x00" + fmt.Sprint(targetABI)
				impIdx, ok = importIndex[impKey]
				if !ok {
					impIdx = len(imports)
					importIndex[impKey] = impIdx
					imports = append(imports, targetName)
					var isig string
					var iabi uint32
					if opts.Lookup != nil {
						isig, iabi = opts.Lookup(targetName)
					}
					_ = iabi
					importSig = append(importSig, isig)
					importABI = append(importABI, uint32(targetABI))
					if os.Getenv("MYOS_IMG_DEBUG") != "" {
						fmt.Fprintf(os.Stderr, "myosimage: import[%d] %s abi=%d sig=%q (ref abi %d)\n", impIdx, targetName, uint32(targetABI), isig, targetABI)
					}
				}
			}
			relOff := syms[i].offset + int(rel.Off())
			if strings.HasPrefix(syms[i].name, "type:.namedata") {
				relOff += 8
			}
			rels = append(rels, relInfo{section: syms[i].section, offset: relOff,
				typ: int(rel.Type()), symIndex: symIdx, importIdx: impIdx, addend: rel.Add()})
		}
		if syms[i].section == 1 && strings.HasPrefix(syms[i].name, "type:.namedata") {
			rels = append(rels, relInfo{section: 1, offset: syms[i].offset, typ: 1, symIndex: i, importIdx: -1, addend: 8})
		}
	}
	var recs bytes.Buffer
	for i, name := range []string{"text", "data"} {
		var p bytes.Buffer
		myosImgPutString(&p, name)
		flags := uint32(0x5) // R+X
		if i == 1 {
			flags = 0x3 // R+W
		}
		_ = binary.Write(&p, binary.LittleEndian, flags)
		secData := text
		if i == 1 {
			secData = data
		}
		_ = binary.Write(&p, binary.LittleEndian, uint32(len(secData)))
		p.Write(secData)
		myosImgPutRecord(&recs, 1, p.Bytes())
	}
	for _, s := range syms {
		var p bytes.Buffer
		myosImgPutString(&p, s.name)
		_ = binary.Write(&p, binary.LittleEndian, uint32(s.section))
		_ = binary.Write(&p, binary.LittleEndian, uint64(s.offset))
		_ = binary.Write(&p, binary.LittleEndian, uint64(s.size))
		_ = binary.Write(&p, binary.LittleEndian, uint32(s.kind))
		_ = binary.Write(&p, binary.LittleEndian, uint32(s.abi))
		myosImgPutRecord(&recs, 2, p.Bytes())
	}
	for i, name := range imports {
		var p bytes.Buffer
		myosImgPutString(&p, name)
		_ = binary.Write(&p, binary.LittleEndian, importABI[i])
		myosImgPutRecord(&recs, 3, p.Bytes())
	}
	{
		var p bytes.Buffer
		_ = binary.Write(&p, binary.LittleEndian, uint32(len(imports)))
		for i, name := range imports {
			myosImgPutString(&p, name)
			myosImgPutString(&p, importSig[i])
		}
		myosImgPutRecord(&recs, 9, p.Bytes())
	}
	for _, rel := range rels {
		var p bytes.Buffer
		_ = binary.Write(&p, binary.LittleEndian, uint32(rel.section))
		_ = binary.Write(&p, binary.LittleEndian, uint64(rel.offset))
		_ = binary.Write(&p, binary.LittleEndian, uint32(rel.typ))
		_ = binary.Write(&p, binary.LittleEndian, uint32(rel.symIndex))
		_ = binary.Write(&p, binary.LittleEndian, uint32(rel.importIdx))
		_ = binary.Write(&p, binary.LittleEndian, int64(rel.addend))
		myosImgPutRecord(&recs, 4, p.Bytes())
	}
	{
		var p bytes.Buffer
		_ = binary.Write(&p, binary.LittleEndian, uint64(typeDescLen))
		_ = binary.Write(&p, binary.LittleEndian, uint64(itabOffset))
		_ = binary.Write(&p, binary.LittleEndian, uint64(itabSize))
		myosImgPutRecord(&recs, 11, p.Bytes())
	}
	var tbuf bytes.Buffer
	myosImgPutString(&tbuf, target)
	myosImgPutRecord(&recs, 5, tbuf.Bytes())
	var hbuf bytes.Buffer
	myosImgPutString(&hbuf, host)
	myosImgPutRecord(&recs, 12, hbuf.Bytes())
	var abuf2 bytes.Buffer
	myosImgPutString(&abuf2, abiMode)
	myosImgPutRecord(&recs, 13, abuf2.Bytes())
	var gbuf bytes.Buffer
	myosImgPutString(&gbuf, goos)
	myosImgPutRecord(&recs, 14, gbuf.Bytes())
	moduleName := opts.ModuleName
	if moduleName == "" {
		moduleName = entryName
		if i := strings.LastIndexByte(moduleName, '.'); i > 0 {
			moduleName = moduleName[:i]
		}
	}
	var mnbuf bytes.Buffer
	myosImgPutString(&mnbuf, moduleName)
	myosImgPutRecord(&recs, 15, mnbuf.Bytes())
	if len(opts.Deps) > 0 {
		var dbuf bytes.Buffer
		_ = binary.Write(&dbuf, binary.LittleEndian, uint32(len(opts.Deps)))
		for _, d := range opts.Deps {
			myosImgPutString(&dbuf, d.Module)
			myosImgPutString(&dbuf, d.Host)
			myosImgPutString(&dbuf, d.SHA)
		}
		myosImgPutRecord(&recs, 16, dbuf.Bytes())
	}
	if metadataExe != "" {
		bi, err := gobuildinfo.ReadFile(metadataExe)
		if err != nil {
			panic("read metadata buildinfo: " + err.Error())
		}
		arch := runtime.GOARCH
		if i := strings.LastIndex(target, "/"); i >= 0 {
			arch = target[i+1:]
		}
		var abuf bytes.Buffer
		myosImgPutString(&abuf, bi.GoVersion+"/"+arch)
		myosImgPutRecord(&recs, 8, abuf.Bytes())
	}
	var pclnData []byte
	goFuncOffset := 0
	sectionCount := uint32(2)
	if metadataExe != "" {
		var rodata []byte
		if myosImgIsPE(metadataExe) {
			pclnData, goFuncOffset, rodata = myosImgReadPEMetadata(metadataExe)
		} else {
			f, err := elf.Open(metadataExe)
			if err != nil {
				panic(err)
			}
			syms, err := f.Symbols()
			if err != nil {
				panic(err)
			}
			pclnSym := myosImgFindELFSymbol(syms, "runtime.pclntab")
			epclnSym := myosImgFindELFSymbol(syms, "runtime.epclntab")
			goFuncSym := myosImgFindELFSymbol(syms, "go:func.*")
			if pclnSym == nil || epclnSym == nil || goFuncSym == nil {
				panic("metadata symbols not found")
			}
			pclnData = append([]byte(nil), myosImgReadELFRange(f, pclnSym.Value, epclnSym.Value)...)
			goFuncOffset = int(goFuncSym.Value - pclnSym.Value)
			rodataSym := myosImgFindELFSymbol(syms, "runtime.rodata")
			erodataSym := myosImgFindELFSymbol(syms, "runtime.erodata")
			if rodataSym != nil && erodataSym != nil && erodataSym.Value > rodataSym.Value {
				rodata = append([]byte(nil), myosImgReadELFRange(f, rodataSym.Value, erodataSym.Value)...)
			}
			f.Close()
		}
		myosImgPutRecord(&recs, 6, pclnData)
		var gbuf bytes.Buffer
		_ = binary.Write(&gbuf, binary.LittleEndian, uint64(goFuncOffset))
		myosImgPutRecord(&recs, 7, gbuf.Bytes())
		if len(rodata) == 0 {
			panic("metadata executable has no runtime.rodata section")
		}
		if len(rodata) > 0 {
			var p bytes.Buffer
			myosImgPutString(&p, "rodata")
			_ = binary.Write(&p, binary.LittleEndian, uint32(0x1)) // R
			_ = binary.Write(&p, binary.LittleEndian, uint32(len(rodata)))
			p.Write(rodata)
			myosImgPutRecord(&recs, 1, p.Bytes())
			sectionCount = 3
		}
	}
	if len(dataGCMask) > 0 {
		myosImgPutRecord(&recs, 17, dataGCMask)
	}
	var hdr bytes.Buffer
	hdr.WriteString("MYXP")
	_ = binary.Write(&hdr, binary.LittleEndian, uint32(1))
	_ = binary.Write(&hdr, binary.LittleEndian, sectionCount)
	_ = binary.Write(&hdr, binary.LittleEndian, uint32(len(syms)))
	_ = binary.Write(&hdr, binary.LittleEndian, uint32(len(imports)))
	_ = binary.Write(&hdr, binary.LittleEndian, uint32(len(rels)))
	_ = binary.Write(&hdr, binary.LittleEndian, uint32(entryIndex))
	hdr.Write(recs.Bytes())
	return myosImgResult{Data: hdr.Bytes(), Symbols: len(syms), Imports: len(imports), Relocs: len(rels), Entry: entryIndex, Text: len(text), DataLen: len(data)}, nil
}

// myosImgIsPE reports whether path is a PE image (by magic, not by name): a
// module-link metadata executable is an ELF container even when the linker
// runs on Windows or the output path ends in .exe.
func myosImgIsPE(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var b [2]byte
	if _, err := io.ReadFull(f, b[:]); err != nil {
		return false
	}
	return b[0] == 'M' && b[1] == 'Z'
}

func myosImgFindELFSymbol(syms []elf.Symbol, name string) *elf.Symbol {
	for i := range syms {
		if syms[i].Name == name {
			return &syms[i]
		}
	}
	return nil
}

func myosImgReadELFRange(f *elf.File, start, end uint64) []byte {
	for _, s := range f.Sections {
		if start >= s.Addr && end <= s.Addr+s.Size {
			d, err := s.Data()
			if err != nil {
				panic(err)
			}
			off := start - s.Addr
			return d[off : off+(end-start)]
		}
	}
	panic(fmt.Sprintf("ELF range %x..%x not in a section", start, end))
}

func myosImgFindPESymbol(syms []*pe.Symbol, name string) *pe.Symbol {
	for _, s := range syms {
		if s.Name == name {
			return s
		}
	}
	return nil
}

func myosImgReadPERange(f *pe.File, start, end uint64) []byte {
	for _, s := range f.Sections {
		secStart := uint64(s.VirtualAddress)
		secEnd := secStart + uint64(s.VirtualSize)
		if start >= secStart && end <= secEnd {
			d, err := s.Data()
			if err != nil {
				panic(err)
			}
			off := start - secStart
			n := end - start
			out := make([]byte, n)
			if off < uint64(len(d)) {
				copy(out, d[off:])
			}
			return out
		}
	}
	panic(fmt.Sprintf("PE range %x..%x not in a section", start, end))
}

func myosImgReadPEMetadata(path string) ([]byte, int, []byte) {
	f, err := pe.Open(path)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	syms := f.Symbols
	rva := func(s *pe.Symbol) uint64 {
		if s == nil || s.SectionNumber <= 0 || int(s.SectionNumber) > len(f.Sections) {
			panic("bad PE metadata symbol")
		}
		return uint64(f.Sections[s.SectionNumber-1].VirtualAddress) + uint64(s.Value)
	}
	pclnSym := myosImgFindPESymbol(syms, "runtime.pclntab")
	epclnSym := myosImgFindPESymbol(syms, "runtime.epclntab")
	goFuncSym := myosImgFindPESymbol(syms, "go:func.*")
	if pclnSym == nil || epclnSym == nil || goFuncSym == nil {
		panic("PE metadata symbols not found")
	}
	pclnRVA := rva(pclnSym)
	pclnData := append([]byte(nil), myosImgReadPERange(f, pclnRVA, rva(epclnSym))...)
	goFuncOffset := int(rva(goFuncSym) - pclnRVA)
	rodataSym := myosImgFindPESymbol(syms, "runtime.rodata")
	erodataSym := myosImgFindPESymbol(syms, "runtime.erodata")
	var rodata []byte
	if rodataSym != nil && erodataSym != nil {
		r0, r1 := rva(rodataSym), rva(erodataSym)
		if r1 > r0 {
			rodata = append([]byte(nil), myosImgReadPERange(f, r0, r1)...)
		}
	}
	return pclnData, goFuncOffset, rodata
}

// myosImgExtractObjects returns every Go object member of a package archive:
// the compiler's Go object (_go_.o) plus one Go object per assembly file
// (cmd/asm writes Go object format too). The package export data member
// (__.PKGDEF) is skipped. A non-archive input is a single Go object.
func myosImgExtractObjects(b []byte) ([][]byte, error) {
	if !bytes.HasPrefix(b, []byte("!<arch>\n")) {
		return [][]byte{b}, nil
	}
	var out [][]byte
	off := 8
	for off+60 <= len(b) {
		h := b[off : off+60]
		name := string(bytes.TrimSpace(h[:16]))
		sizeField := string(bytes.TrimSpace(h[48:58]))
		var size int
		if _, err := fmt.Sscanf(sizeField, "%d", &size); err != nil {
			return nil, err
		}
		data := b[off+60 : off+60+size]
		off += 60 + size
		if off%2 != 0 {
			off++
		}
		if name == "__.PKGDEF" || !bytes.HasPrefix(data, []byte("go object ")) {
			continue
		}
		// The export data section ends at the first "\n!\n"; the Go object
		// payload follows it. Assembly objects have an empty export data
		// section, so the terminator directly follows the header line.
		if i := bytes.Index(data, []byte("\n!\n")); i >= 0 {
			out = append(out, append([]byte(nil), data[i+3:]...))
			continue
		}
		return nil, fmt.Errorf("export data terminator not found in %s", name)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no Go object member found")
	}
	return out, nil
}

func myosImgRefName(r *goobj.Reader, sr goobj.SymRef) string {
	switch sr.PkgIdx {
	case goobj.PkgIdxSelf:
		return r.Sym(sr.SymIdx).Name(r)
	case goobj.PkgIdxNone:
		base := r.NSym() + r.NHashed64def() + r.NHasheddef()
		return r.Sym(uint32(base) + sr.SymIdx).Name(r)
	case goobj.PkgIdxBuiltin:
		name, _ := goobj.BuiltinName(int(sr.SymIdx))
		return name
	default:
		return fmt.Sprintf("pkg=%d", sr.PkgIdx)
	}
}

func myosImgResolveSymIdx(r *goobj.Reader, sr goobj.SymRef) (int, bool) {
	switch sr.PkgIdx {
	case goobj.PkgIdxSelf:
		return int(sr.SymIdx), true
	case goobj.PkgIdxHashed64:
		return r.NSym() + int(sr.SymIdx), true
	case goobj.PkgIdxHashed:
		return r.NSym() + r.NHashed64def() + int(sr.SymIdx), true
	case goobj.PkgIdxNone:
		base := r.NSym() + r.NHashed64def() + r.NHasheddef()
		return base + int(sr.SymIdx), true
	}
	return 0, false
}

// myosImgRefABI returns the ABI version of a symbol reference: for same-object
// references the referenced symbol's ABI; for name references (PkgIdxNone) the
// non-package definition's ABI; for builtins the builtin ABI.
func myosImgRefABI(r *goobj.Reader, sr goobj.SymRef) int {
	switch sr.PkgIdx {
	case goobj.PkgIdxSelf:
		return int(r.Sym(sr.SymIdx).ABI())
	case goobj.PkgIdxNone:
		base := r.NSym() + r.NHashed64def() + r.NHasheddef()
		return int(r.Sym(uint32(base) + sr.SymIdx).ABI())
	case goobj.PkgIdxBuiltin:
		_, abi := goobj.BuiltinName(int(sr.SymIdx))
		return abi
	}
	return 0
}

func myosImgRefNameWithRefs(r *goobj.Reader, sr goobj.SymRef, refs map[goobj.SymRef]string) string {
	if name, ok := refs[sr]; ok {
		return name
	}
	return myosImgRefName(r, sr)
}

func myosImgAlignUp(x, a int) int { return (x + a - 1) &^ (a - 1) }

func myosImgPutString(w *bytes.Buffer, s string) {
	_ = binary.Write(w, binary.LittleEndian, uint32(len(s)))
	w.WriteString(s)
}
func myosImgPutRecord(w *bytes.Buffer, tag uint32, payload []byte) {
	_ = binary.Write(w, binary.LittleEndian, tag)
	_ = binary.Write(w, binary.LittleEndian, uint32(len(payload)))
	w.Write(payload)
}
