package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

func main() {
	const (
		pageExecuteReadWrite = 0x40
		fileMapWrite         = 0x2
		fileMapExecute       = 0x20
	)
	h, err := syscall.CreateFileMapping(syscall.InvalidHandle, nil, pageExecuteReadWrite, 0, 4096, nil)
	if err != nil {
		panic(fmt.Sprintf("CreateFileMapping: %v", err))
	}
	addr, err := syscall.MapViewOfFile(h, fileMapWrite|fileMapExecute, 0, 0, 4096)
	if err != nil {
		panic(fmt.Sprintf("MapViewOfFile: %v", err))
	}
	b := unsafe.Slice((*byte)(unsafe.Pointer(addr)), 4096)
	b[0] = 0x90
	fmt.Printf("map-exec-ok addr=%x first=%x\n", addr, b[0])
}
