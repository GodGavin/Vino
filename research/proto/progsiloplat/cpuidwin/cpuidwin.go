// Package cpuidwin exposes the Win32 affinity calls used by cpuid's Windows
// topology scan.
package cpuidwin

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32                       = windows.NewLazySystemDLL("kernel32.dll")
	procGetCurrentThread           = kernel32.NewProc("GetCurrentThread")
	procGetCurrentProcess          = kernel32.NewProc("GetCurrentProcess")
	procGetProcessAffinityMask     = kernel32.NewProc("GetProcessAffinityMask")
	procSetThreadAffinityMask      = kernel32.NewProc("SetThreadAffinityMask")
	procGetCurrentProcessorNumber  = kernel32.NewProc("GetCurrentProcessorNumber")
	procGetActiveProcessorGroupCnt = kernel32.NewProc("GetActiveProcessorGroupCount")
)

func ActiveProcessorGroupCount() uintptr {
	n, _, _ := procGetActiveProcessorGroupCnt.Call()
	return n
}

func CurrentProcess() uintptr {
	p, _, _ := procGetCurrentProcess.Call()
	return p
}

func ProcessAffinityMask(proc uintptr) (procMask, sysMask uintptr, ok bool) {
	ret, _, _ := procGetProcessAffinityMask.Call(proc, uintptr(unsafe.Pointer(&procMask)), uintptr(unsafe.Pointer(&sysMask)))
	return procMask, sysMask, ret != 0
}

func CurrentThread() uintptr {
	t, _, _ := procGetCurrentThread.Call()
	return t
}

func SetThreadAffinityMask(th, mask uintptr) uintptr {
	prev, _, _ := procSetThreadAffinityMask.Call(th, mask)
	return prev
}

func CurrentProcessorNumber() uint32 {
	n, _, _ := procGetCurrentProcessorNumber.Call()
	return uint32(n)
}
