// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build windows

package runtime

import "unsafe"

// myosDroppedWinCallback is installed in place of a module-registered Windows
// callback when the module is unloaded: if the OS invokes the stale callback
// later, the call lands on host code and returns 0 instead of jumping into the
// unmapped module. It has the same ABI shape as a one-word-argument,
// one-word-result callback such as windows.ThreadProc (func(uintptr) uintptr).
func myosDroppedWinCallback(p uintptr) uintptr { return 0 }

// MyOSDropCallbacksInRange removes Go callbacks registered by a MyOS module
// from the Windows callback table (runtime.cbs). A module can register one via
// syscall.NewCallback / windows.NewCallback (modernc.org/libc's Windows init
// registers ThreadProc); the syscall API has no unregister, so without this
// the callback table keeps a pointer to module code and the mapping can never
// be released.
//
// For every matching entry (winCallbackKey.fn inside [lo, hi)) the index entry
// is deleted and cbs.ctxt[idx].fn is replaced by myosDroppedWinCallback. out
// receives (fn, cdecl, idx) triples so a refused unload can restore them with
// MyOSRestoreCallbacks. It returns the number of dropped callbacks, or -1 when
// more callbacks match than out can hold (nothing is changed then).
func MyOSDropCallbacksInRange(lo, hi uintptr, out []uintptr) int {
	cbsLock()
	defer cbsUnlock()
	if len(cbs.index) == 0 {
		return 0
	}
	count := 0
	for key := range cbs.index {
		fn := uintptr(unsafe.Pointer(key.fn))
		if fn >= lo && fn < hi {
			count++
		}
	}
	if count == 0 {
		return 0
	}
	if count*3 > len(out) {
		return -1
	}
	var stub func(uintptr) uintptr = myosDroppedWinCallback
	stubFv := (*funcval)(*(*unsafe.Pointer)(unsafe.Pointer(&stub)))
	k := 0
	for key, idx := range cbs.index {
		fn := uintptr(unsafe.Pointer(key.fn))
		if fn < lo || fn >= hi {
			continue
		}
		out[k*3] = fn
		if key.cdecl {
			out[k*3+1] = 1
		} else {
			out[k*3+1] = 0
		}
		out[k*3+2] = uintptr(idx)
		k++
		cbs.ctxt[idx].fn = stubFv
		delete(cbs.index, key)
	}
	return count
}

// MyOSRestoreCallbacks puts back callbacks dropped by
// MyOSDropCallbacksInRange (used when an unload is refused for other reasons).
func MyOSRestoreCallbacks(out []uintptr, n int) {
	if n <= 0 {
		return
	}
	cbsLock()
	defer cbsUnlock()
	for i := 0; i < n; i++ {
		fn := (*funcval)(unsafe.Pointer(out[i*3]))
		cdecl := out[i*3+1] != 0
		idx := int(out[i*3+2])
		key := winCallbackKey{fn, cdecl}
		cbs.ctxt[idx].fn = fn
		cbs.index[key] = idx
	}
}
