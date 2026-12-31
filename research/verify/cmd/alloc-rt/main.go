package main

import (
	"fmt"
	"syscall"
	"unsafe"
	_ "unsafe"
)

//go:linkname rtVirtualAlloc runtime._VirtualAlloc
var rtVirtualAlloc uintptr

func main() {
	const (
		memCommitReserve = 0x3000
		pageExecuteRW    = 0x40
	)
	addr, _, err := syscall.Syscall6(rtVirtualAlloc, 4, 0, 4096, memCommitReserve, pageExecuteRW, 0, 0)
	if addr == 0 {
		panic(fmt.Sprintf("VirtualAlloc failed: %v", err))
	}
	b := unsafe.Slice((*byte)(unsafe.Pointer(addr)), 4096)
	b[0] = 0x90
	fmt.Printf("rt-alloc-rwx-ok addr=%x first=%x\n", addr, b[0])
}
