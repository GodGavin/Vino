// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build windows

package myoscore

import (
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	clipUser32  = syscall.NewLazyDLL("user32.dll")
	clipKernel  = syscall.NewLazyDLL("kernel32.dll")
	procOpen    = clipUser32.NewProc("OpenClipboard")
	procClose   = clipUser32.NewProc("CloseClipboard")
	procEmpty   = clipUser32.NewProc("EmptyClipboard")
	procGetData = clipUser32.NewProc("GetClipboardData")
	procSetData = clipUser32.NewProc("SetClipboardData")
	procGAlloc  = clipKernel.NewProc("GlobalAlloc")
	procGLock   = clipKernel.NewProc("GlobalLock")
	procGUnlock = clipKernel.NewProc("GlobalUnlock")
	procGFree   = clipKernel.NewProc("GlobalFree")
)

const (
	cfUnicodeText = 13
	gmemMoveable  = 0x0002
)

// openClipboard retries briefly because another process may hold the clipboard.
func openClipboard() bool {
	for try := 0; try < 20; try++ {
		if r, _, _ := procOpen.Call(0); r != 0 {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

// platformClipboardWrite puts text on the Windows clipboard as CF_UNICODETEXT.
func platformClipboardWrite(text string) bool {
	if !openClipboard() {
		return false
	}
	defer procClose.Call()
	procEmpty.Call()
	u := utf16.Encode([]rune(text))
	u = append(u, 0)
	h, _, _ := procGAlloc.Call(gmemMoveable, uintptr(len(u))*2)
	if h == 0 {
		return false
	}
	p, _, _ := procGLock.Call(h)
	if p == 0 {
		procGFree.Call(h)
		return false
	}
	dst := unsafe.Slice((*uint16)(unsafe.Pointer(p)), len(u))
	copy(dst, u)
	procGUnlock.Call(h)
	if r, _, _ := procSetData.Call(cfUnicodeText, h); r == 0 {
		procGFree.Call(h)
		return false
	}
	return true
}

// platformClipboardRead returns the clipboard's CF_UNICODETEXT content.
func platformClipboardRead() string {
	if !openClipboard() {
		return ""
	}
	defer procClose.Call()
	h, _, _ := procGetData.Call(cfUnicodeText)
	if h == 0 {
		return ""
	}
	p, _, _ := procGLock.Call(h)
	if p == 0 {
		return ""
	}
	defer procGUnlock.Call(h)
	var u []uint16
	for i := 0; i < 1<<22; i++ {
		c := *(*uint16)(unsafe.Pointer(p + uintptr(i)*2))
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return string(utf16.Decode(u))
}
