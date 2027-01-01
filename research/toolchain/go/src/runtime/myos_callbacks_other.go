// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !windows

package runtime

// MyOSDropCallbacksInRange is a no-op on non-Windows hosts: only the Windows
// runtime has the syscall.NewCallback registry (runtime.cbs).
func MyOSDropCallbacksInRange(lo, hi uintptr, out []uintptr) int { return 0 }

// MyOSRestoreCallbacks is a no-op on non-Windows hosts.
func MyOSRestoreCallbacks(out []uintptr, n int) {}
