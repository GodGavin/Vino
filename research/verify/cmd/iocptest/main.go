package main

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

type readReq struct {
	ov     syscall.Overlapped
	buf    []byte
	offset int64
}

func main() {
	const fileSize = 16 * 1024 * 1024
	const readSize = 64 * 1024
	const numReads = fileSize / readSize
	tmp, err := os.CreateTemp(".tmp", "myos-iocp-*")
	if err != nil {
		panic(err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	buf := make([]byte, fileSize)
	for i := range buf {
		buf[i] = byte(i % 251)
	}
	if _, err := tmp.Write(buf); err != nil {
		panic(err)
	}
	if err := tmp.Close(); err != nil {
		panic(err)
	}
	path, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		panic(err)
	}
	h, err := syscall.CreateFile(path, syscall.GENERIC_READ, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil,
		syscall.OPEN_EXISTING, syscall.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		panic(err)
	}
	defer syscall.CloseHandle(h)
	iocp, err := syscall.CreateIoCompletionPort(syscall.InvalidHandle, 0, 0, 0)
	if err != nil {
		panic(err)
	}
	defer syscall.CloseHandle(iocp)
	if _, err := syscall.CreateIoCompletionPort(h, iocp, 0, 0); err != nil {
		panic(err)
	}
	reqs := make([]*readReq, numReads)
	pending := 0
	for i := 0; i < numReads; i++ {
		req := &readReq{buf: make([]byte, readSize), offset: int64(i * readSize)}
		req.ov.Offset = uint32(req.offset)
		req.ov.OffsetHigh = uint32(uint64(req.offset) >> 32)
		reqs[i] = req
		var done uint32
		err := syscall.ReadFile(h, req.buf, &done, &req.ov)
		if err != nil {
			if err == syscall.ERROR_IO_PENDING {
				pending++
				continue
			}
			panic(err)
		}
	}
	completed := 0
	for i := 0; i < numReads; i++ {
		var qty, key uint32
		var ov *syscall.Overlapped
		if err := syscall.GetQueuedCompletionStatus(iocp, &qty, &key, &ov, syscall.INFINITE); err != nil {
			panic(err)
		}
		if ov == nil {
			panic("nil overlapped")
		}
		req := (*readReq)(unsafe.Pointer(ov))
		if int(qty) != readSize {
			panic(fmt.Sprintf("short read: %d", qty))
		}
		if req.buf[0] != byte(req.offset%251) || req.buf[readSize-1] != byte((req.offset+readSize-1)%251) {
			panic("data mismatch")
		}
		completed++
	}
	fmt.Printf("pending=%d completed=%d fileSize=%d\n", pending, completed, fileSize)
	fmt.Println("iocp-ok")
}
