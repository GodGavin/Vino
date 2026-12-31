package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

func main() {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	virtualAlloc := kernel32.NewProc("VirtualAlloc")
	addr, _, err := virtualAlloc.Call(0, 4096, 0x3000, 0x04)
	if addr == 0 {
		panic(fmt.Sprintf("VirtualAlloc failed: %v", err))
	}
	b := unsafe.Slice((*byte)(unsafe.Pointer(addr)), 4096)
	b[0] = 0x90
	fmt.Printf("alloc-rw-ok addr=%x first=%x\n", addr, b[0])
}
