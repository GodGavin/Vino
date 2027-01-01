// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package runtime

import "unsafe"

// pinnedTypemapOwners tracks which module owns each map in pinnedTypemaps.
var pinnedTypemapOwners []*moduledata

// myosPinnedModules keeps every registered module's moduledata reachable from
// a GC root. The runtime chain (firstmoduledata.next / modulesSlice) is not a
// reliable GC root across unlink/relink during a refused unload: the loader
// drops its own references before the reference scan, so without this pin a
// GC during the scan can free a module's moduledata and leave a dangling
// pointer in the chain (observed as a crash in MyOSModuleInUse).
var myosPinnedModules []*moduledata

func myosPinModule(md *moduledata) {
	for _, m := range myosPinnedModules {
		if m == md {
			return
		}
	}
	myosPinnedModules = append(myosPinnedModules, md)
	if MyOSUnloadDebug {
		println("myosPin md", uintptr(unsafe.Pointer(md)), "pinned", len(myosPinnedModules))
	}
}

func myosUnpinModule(md *moduledata) {
	for i, m := range myosPinnedModules {
		if m == md {
			copy(myosPinnedModules[i:], myosPinnedModules[i+1:])
			myosPinnedModules[len(myosPinnedModules)-1] = nil
			myosPinnedModules = myosPinnedModules[:len(myosPinnedModules)-1]
			return
		}
	}
}

// MyOSUnloadDebug enables diagnostic output for physical-unload reference scans.
var MyOSUnloadDebug bool

// MyOSScase aliases the unexported select-case type so the MyOS host loader
// can obtain its canonical type descriptor.
type MyOSScase = scase

// MyOSDebugItab enables diagnostic output in runtime.itabInit.
var MyOSDebugItab bool

// MyOSSetDebugItab toggles the itab diagnostic output.
func MyOSSetDebugItab(v bool) { MyOSDebugItab = v }

// moduleToTypelinks maps from moduledata to the type descriptors named by its
// typelinks. Go 1.27 has this upstream; the Go 1.26 runtime's typelinks are
// []int32 offsets from md.types, so the MyOS 1.26 fork provides the same
// helper here (used by the module type canonicalization below).
var (
	moduleToTypelinks     map[*moduledata][]*_type
	moduleToTypelinksLock mutex
)

func moduleTypelinks(md *moduledata) []*_type {
	lock(&moduleToTypelinksLock)
	if typelinks, ok := moduleToTypelinks[md]; ok {
		unlock(&moduleToTypelinksLock)
		return typelinks
	}
	ret := make([]*_type, 0, len(md.typelinks))
	for _, tl := range md.typelinks {
		ret = append(ret, (*_type)(unsafe.Pointer(md.types+uintptr(tl))))
	}
	if moduleToTypelinks == nil {
		moduleToTypelinks = make(map[*moduledata][]*_type)
	}
	moduleToTypelinks[md] = ret
	unlock(&moduleToTypelinksLock)
	return ret
}

// addModuleItabs adds the pre-compiled itabs from md to the itab hash table.
// Go 1.27 reads them from the linker-emitted itab region (itaboffset/itabsize);
// the Go 1.26 moduledata carries them as md.itablinks.
func addModuleItabs(md *moduledata) {
	for _, i := range md.itablinks {
		itabAdd(i)
	}
}

// MyOSRegisterModule is a prototype fork hook. It links a module's
// moduledata into the runtime chain and publishes its metadata.
// The production version must run under the appropriate world stop and
// validate the module before publication.
func MyOSRegisterModule(p unsafe.Pointer) {
	w := stopTheWorld(stwUnknown)
	md := (*moduledata)(p)
	if MyOSUnloadDebug {
		println("myosRegister md", uintptr(unsafe.Pointer(md)), "last", uintptr(unsafe.Pointer(lastmoduledatap)))
	}
	myosPinModule(md)
	md.next = nil
	lastmoduledatap.next = md
	lastmoduledatap = md
	modulesinit()
	if len(md.pluginpath) >= 12 && md.pluginpath[:12] == "myos/module/" {
		myosTypelinksInitModule(md)
	} else {
		typelinksinit()
	}
	pluginftabverify(md)
	moduledataverify1(md)
	lock(&itabLock)
	addModuleItabs(md)
	unlock(&itabLock)
	startTheWorld(w)
}


// myosModuleHeapSet returns the heap objects reachable from the module's own
// data/bss roots (its globals). References found inside those objects are
// module-internal: e.g. a package-level map's bucket array or a slice backing
// array holding pointers into the module's static data. They must not block a
// physical unload - once the module is unlinked its data roots are gone and the
// GC frees those objects.
func myosModuleHeapSet(md *moduledata) map[uintptr]struct{} {
	return myosHeapReach([][2]uintptr{
		{md.data, md.edata}, {md.bss, md.ebss},
		{md.noptrdata, md.enoptrdata}, {md.noptrbss, md.enoptrbss},
	})
}

// myosHeapReach returns all live heap objects reachable (through pointer
// slots) from the given raw memory ranges.
func myosHeapReach(ranges [][2]uintptr) map[uintptr]struct{} {
	owned := make(map[uintptr]struct{})
	var queue []uintptr
	ptrSize := unsafe.Sizeof(uintptr(0))
	addVal := func(v uintptr) {
		if v == 0 || len(owned) > 400000 {
			return
		}
		s := spanOfHeap(v)
		if s == nil || s.elemsize == 0 || s.nelems == 0 {
			return
		}
		base := s.base()
		if v < base || v >= base+s.elemsize*uintptr(s.nelems) {
			return
		}
		obj := base + ((v-base)/s.elemsize)*s.elemsize
		if _, ok := owned[obj]; ok {
			return
		}
		owned[obj] = struct{}{}
		queue = append(queue, obj)
	}
	scan := func(lo, hi uintptr) {
		for a := lo; a+ptrSize <= hi; a += ptrSize {
			addVal(*(*uintptr)(unsafe.Pointer(a)))
		}
	}
	for _, r := range ranges {
		scan(r[0], r[1])
	}
	for len(queue) > 0 {
		obj := queue[0]
		queue = queue[1:]
		s := spanOfHeap(obj)
		if s == nil || s.allocBits == nil || s.elemsize == 0 || s.nelems == 0 {
			continue
		}
		if s.spanclass.noscan() {
			continue
		}
		objEnd := obj + s.elemsize
		tp := s.typePointersOfUnchecked(obj)
		for {
			var addr uintptr
			if tp, addr = tp.nextFast(); addr == 0 {
				if tp, addr = tp.next(objEnd); addr == 0 {
					break
				}
			}
			addVal(*(*uintptr)(unsafe.Pointer(addr)))
		}
	}
	return owned
}

// MyOSModuleRefs classifies references to a module mapping and can clear the
// host's own data/bss pointers into it. It returns a bitmask:
//
//	1  goroutine stacks
//	2  other loaded modules' data/bss
//	4  host heap objects
//	8  host data/bss pointers that were not cleared
//
// Host data/bss words are runtime scratch fields (e.g. m.morebuf of the
// thread that ran the module's init tasks) and stale host registries that hold
// values from the module's load-time init (e.g. a driver registered in a host
// global). When clearHostData is true such words are zeroed and recorded in
// out as (address, old value) pairs, so the caller can restore them with
// plain stores if the unload is still refused for another reason.
func MyOSModuleRefs(p unsafe.Pointer, base, size uintptr, skips []uintptr, clearHostData bool, out []uintptr) (mask int, cleared int) {
	md := (*moduledata)(p)
	if size == 0 {
		return 1, 0
	}
	targetLo := base
	targetHi := base + size
	w := stopTheWorld(stwUnknown)
	self := getg()
	var pcBuf [128]uintptr
	for _, gp := range allgs {
		if gp == nil || gp == self || gp.stack.lo == 0 {
			continue
		}
		if st := readgstatus(gp); st == _Gdead || st == _Gidle {
			continue
		}
		if pc := gp.syscallpc; pc >= md.text && pc < md.etext {
			mask |= 1
			break
		}
		var u unwinder
		u.init(gp, unwindSilentErrors)
		n := tracebackPCs(&u, 0, pcBuf[:])
		for i := 0; i < n; i++ {
			pc := pcBuf[i]
			if pc > 0 {
				pc--
			}
			if pc >= md.text && pc < md.etext {
				mask |= 1
				break
			}
		}
		if mask&1 != 0 {
			break
		}
	}
	ptrSize := unsafe.Sizeof(uintptr(0))
	m0Lo := uintptr(unsafe.Pointer(&m0))
	m0Hi := m0Lo + unsafe.Sizeof(m{})
	skipWord := func(addr uintptr) bool {
		for k := 0; k+1 < len(skips); k += 2 {
			if addr >= skips[k] && addr < skips[k+1] {
				return true
			}
		}
		return false
	}
	scanRange := func(lo, hi uintptr, host bool) {
		if lo >= hi {
			return
		}
		for addr := lo; addr+ptrSize <= hi; addr += ptrSize {
			if addr < m0Hi && addr+ptrSize > m0Lo {
				continue
			}
			v := *(*uintptr)(unsafe.Pointer(addr))
			if !myosWordInRange(v, targetLo, targetHi) {
				continue
			}
			if skipWord(addr) {
				continue
			}
			if host && clearHostData && len(out) >= (cleared+1)*2 {
				out[cleared*2] = addr
				out[cleared*2+1] = v
				*(*uintptr)(unsafe.Pointer(addr)) = 0
				cleared++
				continue
			}
			if host {
				mask |= 8
			} else {
				mask |= 2
			}
		}
	}
	for md2 := &firstmoduledata; md2 != nil; md2 = md2.next {
		if md2 == md {
			continue
		}
		host := md2 == &firstmoduledata
		for _, r := range [][2]uintptr{
			{md2.data, md2.edata},
			{md2.bss, md2.ebss},
			{md2.noptrdata, md2.enoptrdata},
			{md2.noptrbss, md2.enoptrbss},
		} {
			scanRange(r[0], r[1], host)
		}
	}
	if mask&(1|2) == 0 {
		mdLo := uintptr(unsafe.Pointer(md))
		mdHi := mdLo + unsafe.Sizeof(moduledata{})
		// Heap objects reachable from the module's own data/bss (its globals:
		// maps, slice backing arrays, ...) are module-owned: their pointers
		// into the module are internal and disappear with the module. Only
		// references from host-owned heap objects block the unload.
		owned := myosModuleHeapSet(md)
		fm := &firstmoduledata
		hostOwned := myosHeapReach([][2]uintptr{
			{fm.data, fm.edata}, {fm.bss, fm.ebss},
			{fm.noptrdata, fm.enoptrdata}, {fm.noptrbss, fm.enoptrbss},
		})
		for _, s := range mheap_.allspans {
			if s == nil || s.state.get() != mSpanInUse || s.allocBits == nil || s.elemsize == 0 || s.nelems == 0 {
				continue
			}
			base := s.base()
			noscan := s.spanclass.noscan()
			for i := uintptr(0); i < uintptr(s.nelems); i++ {
				if s.isFree(i) {
					continue
				}
				obj := base + i*s.elemsize
				objEnd := obj + s.elemsize
				if obj < mdHi && objEnd > mdLo {
					continue
				}
				if myosIsRuntimeObject(obj, objEnd) {
					continue
				}
				if _, ok := owned[obj]; ok {
					continue
				}
				if _, ok := hostOwned[obj]; !ok {
					// Not reachable from the host's own globals and not from the
					// module: runtime-internal bookkeeping (finalizer/cleanup
					// records, specials, ...) or unreachable garbage. It cannot
					// keep the module alive for the host, so it does not block
					// the unload.
					continue
				}
				skip := false
				for k := 0; k+1 < len(skips); k += 2 {
					if obj < skips[k+1] && objEnd > skips[k] {
						skip = true
						break
					}
				}
				if skip || noscan {
					continue
				}
				tp := s.typePointersOfUnchecked(obj)
				for {
					var addr uintptr
					if tp, addr = tp.nextFast(); addr == 0 {
						if tp, addr = tp.next(objEnd); addr == 0 {
							break
						}
					}
					v := *(*uintptr)(unsafe.Pointer(addr))
					if myosWordInRange(v, targetLo, targetHi) {
						if MyOSUnloadDebug {
							println("myosUnload: host heap ref obj", obj, "size", s.elemsize, "off", addr-obj, "val", v)
						}
						mask |= 4
						break
					}
				}
				if mask&4 != 0 {
					break
				}
			}
			if mask&4 != 0 {
				break
			}
		}
	}
	startTheWorld(w)
	return mask, cleared
}

// MyOSUnregisterModule removes a module from the runtime module chain. It is
// only safe for a quiescent module with no types/itabs and no live callers;
// the host loader must enforce those preconditions and unmap the image only
// after this returns.
// MyOSModuleInUse conservatively reports whether any goroutine stack still
// contains a code address in the module's text range. It is used to refuse
// physical unload while module code may still be running. Hidden references
// in the host heap are not covered by this check.
func myosWordInRange(v, lo, hi uintptr) bool {
	return v >= lo && v < hi
}

func myosScanWords(lo, hi, targetLo, targetHi uintptr) bool {
	ptrSize := unsafe.Sizeof(uintptr(0))
	for addr := lo; addr+ptrSize <= hi; addr += ptrSize {
		v := *(*uintptr)(unsafe.Pointer(addr))
		if myosWordInRange(v, targetLo, targetHi) {
			return true
		}
	}
	return false
}

func myosScanWordsSkipping(lo, hi, skipLo, skipHi, targetLo, targetHi uintptr) bool {
	if lo < skipHi && hi > skipLo {
		if lo < skipLo && myosScanWords(lo, skipLo, targetLo, targetHi) {
			return true
		}
		if hi > skipHi && myosScanWords(skipHi, hi, targetLo, targetHi) {
			return true
		}
		return false
	}
	return myosScanWords(lo, hi, targetLo, targetHi)
}

func myosIsRuntimeObject(obj, objEnd uintptr) bool {
	for _, gp := range allgs {
		if gp == nil {
			continue
		}
		lo := uintptr(unsafe.Pointer(gp))
		if obj < lo+unsafe.Sizeof(g{}) && objEnd > lo {
			return true
		}
	}
	for mp := allm; mp != nil; mp = mp.alllink {
		lo := uintptr(unsafe.Pointer(mp))
		if obj < lo+unsafe.Sizeof(m{}) && objEnd > lo {
			return true
		}
		if n := cap(mp.profStack); n > 0 && len(mp.profStack) > 0 {
			lo = uintptr(unsafe.Pointer(&mp.profStack[0]))
			if obj < lo+uintptr(n)*unsafe.Sizeof(uintptr(0)) && objEnd > lo {
				return true
			}
		}
	}
	for mp := sched.freem; mp != nil; mp = mp.freelink {
		lo := uintptr(unsafe.Pointer(mp))
		if obj < lo+unsafe.Sizeof(m{}) && objEnd > lo {
			return true
		}
		if n := cap(mp.profStack); n > 0 && len(mp.profStack) > 0 {
			lo = uintptr(unsafe.Pointer(&mp.profStack[0]))
			if obj < lo+uintptr(n)*unsafe.Sizeof(uintptr(0)) && objEnd > lo {
				return true
			}
		}
	}
	for _, pp := range allp {
		if pp == nil {
			continue
		}
		lo := uintptr(unsafe.Pointer(pp))
		if obj < lo+unsafe.Sizeof(p{}) && objEnd > lo {
			return true
		}
		if pp.mcache != nil {
			lo = uintptr(unsafe.Pointer(pp.mcache))
			if obj < lo+unsafe.Sizeof(mcache{}) && objEnd > lo {
				return true
			}
		}
	}
	for _, sp := range mheap_.allspans {
		if sp == nil {
			continue
		}
		lo := uintptr(unsafe.Pointer(sp))
		if obj < lo+unsafe.Sizeof(mspan{}) && objEnd > lo {
			return true
		}
	}
	return false
}

func myosHeapHasRef(targetLo, targetHi, skipLo, skipHi uintptr, skips []uintptr) bool {
	ptrSize := unsafe.Sizeof(uintptr(0))
	found := false
	check := func(obj, addr, elemsize uintptr) bool {
		v := *(*uintptr)(unsafe.Pointer(addr))
		if !myosWordInRange(v, targetLo, targetHi) {
			return false
		}
		if MyOSUnloadDebug {
			println("myosUnload: heap obj", obj, "size", elemsize, "off", addr-obj, "val", v, "targetLo", targetLo, "targetHi", targetHi)
			for k := uintptr(0); k < elemsize && k < 128; k += ptrSize {
				println("  word", k, *(*uintptr)(unsafe.Pointer(obj + k)))
			}
			return true
		}
		return true
	}
	for _, s := range mheap_.allspans {
		if s == nil || s.state.get() != mSpanInUse || s.allocBits == nil || s.elemsize == 0 || s.nelems == 0 {
			continue
		}
		base := s.base()
		noscan := s.spanclass.noscan()
		for i := uintptr(0); i < uintptr(s.nelems); i++ {
			if s.isFree(i) {
				continue
			}
			obj := base + i*s.elemsize
			objEnd := obj + s.elemsize
			if obj < skipHi && objEnd > skipLo {
				continue
			}
			if myosIsRuntimeObject(obj, objEnd) {
				continue
			}
			skip := false
			for k := 0; k+1 < len(skips); k += 2 {
				if obj < skips[k+1] && objEnd > skips[k] {
					skip = true
					break
				}
			}
			if skip {
				continue
			}
			if noscan {
				// Non-pointer objects are pure data by construction (string
				// bytes, []byte buffers, ...); the GC never treats their words
				// as references. Scanning them for words that happen to fall
				// inside the module range produced false positives on macOS,
				// where module mappings are loaded at low addresses that
				// coincide with ordinary text bytes (observed: a 64-byte
				// buffer word 0x54xxxxx inside the mapping). Real references -
				// including the `hold` demo, which keeps an []unsafe.Pointer
				// (a pointer-containing object) - are found below.
				continue
			}
			// Pointer-containing object: scan exactly the GC pointer slots
			// from the object's type bitmap, so padding is never inspected.
			tp := s.typePointersOfUnchecked(obj)
			for {
				var addr uintptr
				if tp, addr = tp.nextFast(); addr == 0 {
					if tp, addr = tp.next(objEnd); addr == 0 {
						break
					}
				}
				if check(obj, addr, s.elemsize) {
					if !MyOSUnloadDebug {
						return true
					}
					found = true
				}
			}
		}
	}
	return found
}

func MyOSModuleInUse(p unsafe.Pointer, base, size uintptr, skips []uintptr) bool {
	md := (*moduledata)(p)
	if size == 0 {
		return true
	}
	targetLo := base
	targetHi := base + size
	w := stopTheWorld(stwUnknown)
	inUse := false
	self := getg()
	var pcBuf [128]uintptr
	for _, gp := range allgs {
		if gp == nil || gp == self || gp.stack.lo == 0 {
			continue
		}
		// A dead or idle goroutine cannot be executing module code. Goroutines
		// are cached in gFree after they exit and keep their old stack (with
		// stale return addresses from the module run they performed), so
		// unwinding them would report phantom references and wrongly refuse a
		// physical unload (observed on macOS: `unload gen 2` refused right
		// after a run whose module goroutine had already exited).
		if st := readgstatus(gp); st == _Gdead || st == _Gidle {
			continue
		}
		if pc := gp.syscallpc; pc >= md.text && pc < md.etext {
			if MyOSUnloadDebug {
				println("myosUnload: goroutine syscallpc", pc, "text", md.text, "etext", md.etext)
			}
			inUse = true
			break
		}
		var u unwinder
		u.init(gp, unwindSilentErrors)
		n := tracebackPCs(&u, 0, pcBuf[:])
		for i := 0; i < n; i++ {
			pc := pcBuf[i]
			if pc > 0 {
				pc--
			}
			if pc >= md.text && pc < md.etext {
				if MyOSUnloadDebug {
					println("myosUnload: goroutine pc", pc, "text", md.text, "etext", md.etext)
				}
				inUse = true
				break
			}
		}
		if inUse {
			break
		}
	}
	if !inUse {
		if MyOSUnloadDebug {
			println("myosPinned len", len(myosPinnedModules), "target", uintptr(unsafe.Pointer(md)))
			for _, pm := range myosPinnedModules {
				println("  pinned", uintptr(unsafe.Pointer(pm)))
			}
		}
		m0Lo := uintptr(unsafe.Pointer(&m0))
		m0Hi := m0Lo + unsafe.Sizeof(m{})
		for md2 := &firstmoduledata; md2 != nil; md2 = md2.next {
			if MyOSUnloadDebug {
				println("myosUnload: chain md2", uintptr(unsafe.Pointer(md2)))
				println("myosUnload: chain next", uintptr(unsafe.Pointer(md2.next)))
			}
			if md2 == md {
				continue
			}
			for _, r := range [][2]uintptr{
				{md2.data, md2.edata},
				{md2.bss, md2.ebss},
				{md2.noptrdata, md2.enoptrdata},
				{md2.noptrbss, md2.enoptrbss},
			} {
				if r[0] < r[1] && myosScanWordsSkipping(r[0], r[1], m0Lo, m0Hi, targetLo, targetHi) {
					if MyOSUnloadDebug {
						println("myosUnload: global md2", uintptr(unsafe.Pointer(md2)), "rangeLo", r[0], "rangeHi", r[1])
					}
					inUse = true
					break
				}
			}
			if inUse {
				break
			}
		}
	}
	if !inUse {
		mdLo := uintptr(unsafe.Pointer(md))
		mdHi := mdLo + unsafe.Sizeof(moduledata{})
		inUse = myosHeapHasRef(targetLo, targetHi, mdLo, mdHi, skips)
	}
	startTheWorld(w)
	return inUse
}

// myosDropModuleTypelinks removes the runtime's per-module typelink cache entry
// for md and clears its pointer slots so the module's type descriptors are not
// retained by runtime caches during a restricted unload. The cache is rebuilt
// lazily (and by MyOSRestoreModuleUnload on refusal).
func myosDropModuleTypelinks(md *moduledata) {
	lock(&moduleToTypelinksLock)
	if sl, ok := moduleToTypelinks[md]; ok {
		for i := range sl {
			sl[i] = nil
		}
		delete(moduleToTypelinks, md)
	}
	unlock(&moduleToTypelinksLock)
}

func myosDropTypemap(md *moduledata) {
	if md.typemap == nil {
		return
	}
	oldMaps := pinnedTypemaps
	oldOwners := pinnedTypemapOwners
	maps := oldMaps[:0]
	owners := oldOwners[:0]
	for i, owner := range oldOwners {
		if owner == md {
			continue
		}
		maps = append(maps, oldMaps[i])
		owners = append(owners, owner)
	}
	pinnedTypemaps = maps
	pinnedTypemapOwners = owners
	for i := len(maps); i < len(oldMaps); i++ {
		oldMaps[i] = nil
		oldOwners[i] = nil
	}
	clear(md.typemap)
	md.typemap = nil
}

type myosPreparedUnload struct {
	md         *moduledata
	prev       *moduledata
	next       *moduledata
	itabPtr    unsafe.Pointer
	itabCount  int
	hadTypemap bool
}

func myosUnlinkModuleLocked(md *moduledata) (*moduledata, *moduledata) {
	prev := &firstmoduledata
	for prev.next != nil && prev.next != md {
		prev = prev.next
	}
	if prev.next != md {
		if MyOSUnloadDebug {
			println("myosUnlink: not in chain md", uintptr(unsafe.Pointer(md)))
		}
		return nil, nil
	}
	next := md.next
	if MyOSUnloadDebug {
		println("myosUnlink md", uintptr(unsafe.Pointer(md)), "prev", uintptr(unsafe.Pointer(prev)), "next", uintptr(unsafe.Pointer(next)))
	}
	prev.next = next
	if lastmoduledatap == md {
		lastmoduledatap = prev
	}
	md.next = nil
	modulesinit()
	return prev, next
}

func myosRelinkModuleLocked(md *moduledata, prev, next *moduledata) {
	if MyOSUnloadDebug {
		println("myosRelink md", uintptr(unsafe.Pointer(md)), "prev", uintptr(unsafe.Pointer(prev)), "next", uintptr(unsafe.Pointer(next)))
	}
	if prev == nil {
		return
	}
	md.next = next
	prev.next = md
	if lastmoduledatap == prev {
		lastmoduledatap = md
	}
	modulesinit()
}

func myosRemoveModuleItabs(md *moduledata) []*itab {
	if md.types == md.etypes {
		return nil
	}
	lock(&itabLock)
	old := itabTable
	var kept, removed []*itab
	if old != nil {
		base := unsafe.Pointer(&old.entries)
		ptrSize := unsafe.Sizeof(uintptr(0))
		for i := uintptr(0); i < old.size; i++ {
			it := *(**itab)(unsafe.Add(base, i*ptrSize))
			if it == nil {
				continue
			}
			ty := uintptr(unsafe.Pointer(it.Type))
			in := uintptr(unsafe.Pointer(it.Inter))
			if (ty >= md.types && ty < md.etypes) || (in >= md.types && in < md.etypes) {
				removed = append(removed, it)
			} else {
				kept = append(kept, it)
			}
		}
	}
	itabTableInit.size = itabInitSize
	itabTableInit.count = 0
	for i := range itabTableInit.entries {
		itabTableInit.entries[i] = nil
	}
	itabTable = &itabTableInit
	for _, it := range kept {
		itabAdd(it)
	}
	unlock(&itabLock)
	return removed
}

// MyOSPrepareModuleUnload removes a module's itabs and typemap from runtime
// globals before the loader runs GC and reference scans. The returned token
// must be passed to MyOSRestoreModuleUnload on failure or
// MyOSDiscardModuleUnload on success.
func MyOSPrepareModuleUnload(p unsafe.Pointer) unsafe.Pointer {
	md := (*moduledata)(p)
	w := stopTheWorld(stwUnknown)
	removed := myosRemoveModuleItabs(md)
	had := md.typemap != nil
	myosDropTypemap(md)
	myosDropModuleTypelinks(md)
	tok := (*myosPreparedUnload)(persistentalloc(unsafe.Sizeof(myosPreparedUnload{}), unsafe.Sizeof(uintptr(0)), &memstats.other_sys))
	tok.md = md
	// Keep the module linked into the runtime module chain (and therefore in
	// activeModules) while the loader runs the reference-scan GCs: the GC
	// must keep scanning the module's data roots, otherwise the module's own
	// heap objects (e.g. package-level maps and driver objects created during
	// init) are collected during the scan; if the unload is then refused and
	// the module restored, those globals hold stale pointers and the next GC
	// dies with "found bad pointer in Go heap". The module is unlinked only
	// on commit, in MyOSUnregisterModule. MyOSModuleInUse already skips the
	// target module when it walks the module chain.
	tok.prev, tok.next = nil, nil
	tok.hadTypemap = had
	tok.itabCount = len(removed)
	if len(removed) > 0 {
		ptrSize := unsafe.Sizeof(uintptr(0))
		arr := persistentalloc(uintptr(len(removed))*ptrSize, ptrSize, &memstats.other_sys)
		for i, it := range removed {
			*(**itab)(unsafe.Add(arr, uintptr(i)*ptrSize)) = it
		}
		tok.itabPtr = arr
	}
	startTheWorld(w)
	return unsafe.Pointer(tok)
}

// MyOSRestoreModuleUnload restores itabs and typemap after a refused unload.
func MyOSRestoreModuleUnload(tokp unsafe.Pointer) {
	if tokp == nil {
		return
	}
	tok := (*myosPreparedUnload)(tokp)
	w := stopTheWorld(stwUnknown)
	if tok.prev != nil || tok.next != nil {
		myosRelinkModuleLocked(tok.md, tok.prev, tok.next)
	}
	if tok.hadTypemap && tok.md.typemap == nil {
		myosTypelinksInitModule(tok.md)
	}
	if tok.itabPtr != nil {
		ptrSize := unsafe.Sizeof(uintptr(0))
		lock(&itabLock)
		for i := 0; i < tok.itabCount; i++ {
			it := *(**itab)(unsafe.Add(tok.itabPtr, uintptr(i)*ptrSize))
			itabAdd(it)
		}
		unlock(&itabLock)
	}
	startTheWorld(w)
}

// MyOSDiscardModuleUnload drops references to a committed unload token.
func MyOSDiscardModuleUnload(tokp unsafe.Pointer) {
	if tokp == nil {
		return
	}
	tok := (*myosPreparedUnload)(tokp)
	tok.md = nil
	tok.prev = nil
	tok.next = nil
	tok.itabPtr = nil
	tok.itabCount = 0
}

// MyOSRestoreModuleTypemap rebuilds a dropped module typemap after a refused
// unload.
func MyOSRestoreModuleTypemap(p unsafe.Pointer) {
	md := (*moduledata)(p)
	w := stopTheWorld(stwUnknown)
	if md.typemap == nil {
		myosTypelinksInitModule(md)
	}
	startTheWorld(w)
}

// MyOSModuleHasItabs reports whether the runtime itab table contains an itab
// whose concrete or interface type lies in the module's type range.
func MyOSModuleHasItabs(p unsafe.Pointer) bool {
	md := (*moduledata)(p)
	if md.types == md.etypes {
		return false
	}
	lock(&itabLock)
	t := itabTable
	found := false
	if t != nil {
		base := unsafe.Pointer(&t.entries)
		ptrSize := unsafe.Sizeof(uintptr(0))
		for i := uintptr(0); i < t.size; i++ {
			it := *(**itab)(unsafe.Add(base, i*ptrSize))
			if it == nil {
				continue
			}
			ty := uintptr(unsafe.Pointer(it.Type))
			in := uintptr(unsafe.Pointer(it.Inter))
			if (ty >= md.types && ty < md.etypes) || (in >= md.types && in < md.etypes) {
				found = true
				break
			}
		}
	}
	unlock(&itabLock)
	return found
}

func MyOSUnregisterModule(p unsafe.Pointer) {
	w := stopTheWorld(stwUnknown)
	md := (*moduledata)(p)
	myosDropTypemap(md)
	myosDropModuleTypelinks(md)
	myosUnlinkModuleLocked(md)
	myosUnpinModule(md)
	startTheWorld(w)
}

// MyOSRunInitTask is a prototype fork hook for running a module init task.
func MyOSRunInitTask(p unsafe.Pointer) {
	doInit([]*initTask{(*initTask)(p)})
}

func myosTypePkgPath(t *_type) string {
	ut := t.Uncommon()
	if ut == nil {
		return ""
	}
	return resolveNameOff(unsafe.Pointer(t), ut.PkgPath).Name()
}

func myosIsModulePrivate(t *_type) bool {
	p := myosTypePkgPath(t)
	return len(p) >= 5 && p[:5] == "myos/"
}

// myosModuleFamily returns the entry package path of a MyOS module
// (myos/<name>); the host and plain main packages are not shared families.
func myosModuleFamily(md *moduledata) string {
	n := md.modulename
	if len(n) >= 5 && n[:5] == "myos/" {
		return n
	}
	return ""
}

// myosTypelinksInitModule canonicalizes identical types across modules using
// typesEqual, following Go's type-identity rules:
//   - types defined by a module package (myos/... package path) and types
//     identical to a host type are shared across all modules;
//   - compiler-generated unnamed types (generic shape structs, stdlib
//     generic instantiations emitted per image, ...) are only unified with
//     earlier generations of the same module package (the hot-update
//     family), never with unrelated modules.
//
// The second rule keeps independent modules independent: an unrelated module
// must not hold type descriptors that point into another module's mapping,
// otherwise physically unloading that other module would have to be refused
// even though the two programs have nothing to do with each other. Within one
// hot-update family all identical types (including shape/generic types) still
// share one descriptor, preserving cross-generation type and itab identity.
func myosTypelinksInitModule(md *moduledata) {
	type cand struct {
		t      *_type
		family string
		host   bool
	}
	typehash := make(map[uint32][]cand)
	modules := activeModules()
	for _, prev := range modules {
		if prev == md {
			break
		}
		fam := myosModuleFamily(prev)
		isHost := prev == &firstmoduledata
		for _, tl := range prev.typelinks {
			t := (*_type)(unsafe.Pointer(prev.types + uintptr(tl)))
			if prev.typemap != nil {
				if ct := prev.typemap[typeOff(tl)]; ct != nil {
					t = ct
				}
			}
			found := false
			for _, c := range typehash[t.Hash] {
				if c.t == t && c.family == fam && c.host == isHost {
					found = true
					break
				}
			}
			if !found {
				typehash[t.Hash] = append(typehash[t.Hash], cand{t, fam, isHost})
			}
		}
	}
	family := myosModuleFamily(md)
	mdTypelinks := md.typelinks
	if md.typemap == nil {
		tm := make(map[typeOff]*_type, len(mdTypelinks))
		pinnedTypemaps = append(pinnedTypemaps, tm)
		pinnedTypemapOwners = append(pinnedTypemapOwners, md)
		md.typemap = tm
	}
	for _, tl := range mdTypelinks {
		t := (*_type)(unsafe.Pointer(md.types + uintptr(tl)))
		set := t
		private := myosIsModulePrivate(t)
		for _, c := range typehash[t.Hash] {
			// Unnamed / stdlib-generated types only unify inside the same
			// module family or with the host; module-private types and
			// host types keep global identity.
			if !private && !c.host && (family == "" || c.family != family) {
				continue
			}
			seen := map[_typePair]struct{}{}
			if typesEqual(t, c.t, seen) {
				set = c.t
				break
			}
		}
		md.typemap[typeOff(tl)] = set
	}
	// The hash buckets are scratch state. Clear their pointer slots so the
	// garbage arrays left on the host heap do not keep pointers into prior
	// modules that may be physically unloaded later.
	for _, sl := range typehash {
		for i := range sl {
			sl[i].t = nil
		}
	}
}

// MyOSGetItab returns the runtime's canonical itab for an interface and
// concrete type, creating it if necessary. The loader uses it after type
// canonicalization to point static interface conversions at the same itab
// across module generations.
func MyOSGetItab(inter, typ unsafe.Pointer) unsafe.Pointer {
	return unsafe.Pointer(getitab((*interfacetype)(inter), (*_type)(typ), false))
}

// MyOSLookupTypeMap exposes the module typemap for prototype verification.
func MyOSLookupTypeMap(p unsafe.Pointer, off int32) unsafe.Pointer {
	md := (*moduledata)(p)
	if md.typemap == nil {
		return nil
	}
	return unsafe.Pointer(md.typemap[typeOff(off)])
}

// MyOSHostTypes returns the unique type descriptors registered in the host
// moduledata typelinks. The MyOS host loader uses it to build a canonical
// "type:<name>" export table automatically instead of listing host types by
// hand.
func MyOSHostTypes() []unsafe.Pointer {
	var out []unsafe.Pointer
	seen := make(map[*_type]bool)
	for _, md := range activeModules() {
		for _, tl := range md.typelinks {
			t := (*_type)(unsafe.Pointer(md.types + uintptr(tl)))
			if md.typemap != nil {
				if ct := md.typemap[typeOff(tl)]; ct != nil {
					t = ct
				}
			}
			if t == nil || seen[t] {
				continue
			}
			if myosIsModulePrivate(t) {
				continue
			}
			seen[t] = true
			out = append(out, unsafe.Pointer(t))
		}
	}
	return out
}

// MyOSSetModule tags the current goroutine with a MyOS/Vino module generation
// ID (0 = host). Goroutines created from a tagged goroutine inherit the tag.
// The host loader's stdio hook uses the tag to route module reads/writes on
// os.Stdin/os.Stdout/os.Stderr to that module's own virtual terminal.
//
//go:nosplit
func MyOSSetModule(id int32) {
	getg().myosModule = id
}

// MyOSCurrentModule returns the module generation tag of the current
// goroutine (0 = host).
//
//go:nosplit
func MyOSCurrentModule() int32 {
	return getg().myosModule
}
