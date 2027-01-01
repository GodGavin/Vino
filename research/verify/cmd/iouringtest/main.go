package main

import (
	"fmt"
	"os"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	sysIOUringSetup = 425
	sysIOUringEnter = 426

	ioringOffSQRing = 0
	ioringOffCQRing = 0x8000000
	ioringOffSQEs   = 0x10000000

	ioringEnterGetEvents = 1
	ioringOpRead         = 22
)

type sqringOffsets struct {
	head, tail, ringMask, ringEntries, flags, dropped, array, resv1 uint32
	resv2                                                          uint64
}
type cqringOffsets struct {
	head, tail, ringMask, ringEntries, overflow, cqes, flags, resv1 uint32
	resv2                                                          uint64
}
type ioURingParams struct {
	sqEntries, cqEntries, flags, sqThreadCPU, sqThreadIdle, features, wqFD uint32
	resv                                                                   [3]uint32
	sqOff                                                                  sqringOffsets
	cqOff                                                                  cqringOffsets
}

func poweroff(code int) {
	syscall.Sync()
	syscall.Reboot(syscall.LINUX_REBOOT_CMD_POWER_OFF)
	os.Exit(code)
}

func main() {
	fmt.Printf("params size=%d sqoff=%d cqoff=%d\n", unsafe.Sizeof(ioURingParams{}), unsafe.Sizeof(sqringOffsets{}), unsafe.Sizeof(cqringOffsets{}))
	fd, err := syscall.Open("/mod29data.txt", syscall.O_RDONLY, 0)
	if err != nil {
		fmt.Printf("open-error %v\n", err)
		poweroff(1)
	}
	var params ioURingParams
	r1, _, errno := syscall.Syscall(sysIOUringSetup, 8, uintptr(unsafe.Pointer(&params)), 0)
	if errno != 0 {
		fmt.Printf("setup-error %v\n", errno)
		poweroff(1)
	}
	ringFD := int(r1)
	fmt.Printf("ringFD=%d sqEntries=%d cqEntries=%d sqArrayOff=%d cqCqesOff=%d\n", ringFD, params.sqEntries, params.cqEntries, params.sqOff.array, params.cqOff.cqes)
	sqSize := int(params.sqOff.array + params.sqEntries*4)
	cqSize := int(params.cqOff.cqes + params.cqEntries*16)
	sqesSize := int(params.sqEntries * 64)
	sqRing, err := syscall.Mmap(ringFD, ioringOffSQRing, sqSize, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		fmt.Printf("mmap-sq-error %v\n", err)
		poweroff(1)
	}
	cqRing, err := syscall.Mmap(ringFD, ioringOffCQRing, cqSize, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		fmt.Printf("mmap-cq-error %v\n", err)
		poweroff(1)
	}
	sqes, err := syscall.Mmap(ringFD, ioringOffSQEs, sqesSize, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		fmt.Printf("mmap-sqes-error %v\n", err)
		poweroff(1)
	}
	sqBase := uintptr(unsafe.Pointer(&sqRing[0]))
	cqBase := uintptr(unsafe.Pointer(&cqRing[0]))
	sqesBase := uintptr(unsafe.Pointer(&sqes[0]))
	sqTail := (*uint32)(unsafe.Pointer(sqBase + uintptr(params.sqOff.tail)))
	sqArray := (*uint32)(unsafe.Pointer(sqBase + uintptr(params.sqOff.array)))
	cqHead := (*uint32)(unsafe.Pointer(cqBase + uintptr(params.cqOff.head)))
	cqTail := (*uint32)(unsafe.Pointer(cqBase + uintptr(params.cqOff.tail)))
	cqesBase := cqBase + uintptr(params.cqOff.cqes)

	sqe := sqesBase
	for i := 0; i < 64; i++ {
		*(*byte)(unsafe.Pointer(sqe + uintptr(i))) = 0
	}
	buf := make([]byte, 5)
	*(*byte)(unsafe.Pointer(sqe + 0)) = ioringOpRead
	*(*int32)(unsafe.Pointer(sqe + 4)) = int32(fd)
	*(*uint64)(unsafe.Pointer(sqe + 8)) = 0
	*(*uint64)(unsafe.Pointer(sqe + 16)) = uint64(uintptr(unsafe.Pointer(&buf[0])))
	*(*uint32)(unsafe.Pointer(sqe + 24)) = uint32(len(buf))
	*(*uint64)(unsafe.Pointer(sqe + 32)) = 0x1234
	*sqArray = 0
	atomic.StoreUint32(sqTail, 1)
	_, _, errno = syscall.Syscall6(sysIOUringEnter, uintptr(ringFD), 1, 1, ioringEnterGetEvents, 0, 0)
	if errno != 0 {
		fmt.Printf("enter-error %v\n", errno)
		poweroff(1)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		head := atomic.LoadUint32(cqHead)
		tail := atomic.LoadUint32(cqTail)
		if tail != head {
			break
		}
		if time.Now().After(deadline) {
			fmt.Println("io-uring-timeout")
			poweroff(1)
		}
		_, _, errno = syscall.Syscall6(sysIOUringEnter, uintptr(ringFD), 0, 1, ioringEnterGetEvents, 0, 0)
		if errno != 0 && errno != syscall.EINTR {
			fmt.Printf("enter-wait-error %v\n", errno)
			break
		}
	}
	head := atomic.LoadUint32(cqHead)
	tail := atomic.LoadUint32(cqTail)
	if tail == head {
		fmt.Println("io-uring-no-cqe")
		poweroff(1)
	}
	cqe := cqesBase + uintptr(head%params.cqEntries)*16
	userData := *(*uint64)(unsafe.Pointer(cqe))
	res := *(*int32)(unsafe.Pointer(cqe + 8))
	flags := *(*uint32)(unsafe.Pointer(cqe + 12))
	n := int(res)
	if n < 0 || n > len(buf) {
		n = 0
	}
	fmt.Printf("io-uring cqe user=%x res=%d flags=%x data=%q\n", userData, res, flags, buf[:n])
	atomic.StoreUint32(cqHead, head+1)
	if res == 5 && string(buf) == "hello" {
		fmt.Println("io-uring-ok")
	} else {
		fmt.Println("io-uring-bad")
	}
	syscall.Munmap(sqRing)
	syscall.Munmap(cqRing)
	syscall.Munmap(sqes)
	syscall.Close(fd)
	syscall.Close(ringFD)
	syscall.Sync()
	syscall.Reboot(syscall.LINUX_REBOOT_CMD_POWER_OFF)
	for {
		runtime.Gosched()
	}
}
