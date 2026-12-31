// Package procwin exposes the Windows process/psapi calls used by the
// prometheus process collector.
package procwin

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modpsapi    = syscall.NewLazyDLL("psapi.dll")
	modkernel32 = syscall.NewLazyDLL("kernel32.dll")

	procGetProcessMemoryInfo  = modpsapi.NewProc("GetProcessMemoryInfo")
	procGetProcessHandleCount = modkernel32.NewProc("GetProcessHandleCount")
)

type processMemoryCounters struct {
	_                          uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
}

func CanCollectProcess() bool { return true }

func OpenProcess(pid int) (uintptr, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ, false, uint32(pid))
	return uintptr(h), err
}

func CloseHandle(h uintptr) { _ = windows.CloseHandle(windows.Handle(h)) }

// ProcessTimes returns the process start, kernel and user times in 100ns units
// converted to Unix nanoseconds (Filetime.Nanoseconds()).
func ProcessTimes(h uintptr) (startNs, kernelNs, userNs int64, err error) {
	var st, et, kt, ut windows.Filetime
	if err = windows.GetProcessTimes(windows.Handle(h), &st, &et, &kt, &ut); err != nil {
		return 0, 0, 0, err
	}
	return st.Nanoseconds(), kt.Nanoseconds(), ut.Nanoseconds(), nil
}

func ProcessMemory(h uintptr) (workingSet, privateUsage uint64, err error) {
	mem := processMemoryCounters{}
	r1, _, e := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&mem)), uintptr(unsafe.Sizeof(mem)))
	if r1 != 1 {
		return 0, 0, e
	}
	return uint64(mem.WorkingSetSize), uint64(mem.PrivateUsage), nil
}

func ProcessHandleCount(h uintptr) (uint32, error) {
	var count uint32
	r1, _, e := procGetProcessHandleCount.Call(uintptr(h), uintptr(unsafe.Pointer(&count)))
	if r1 != 1 {
		return 0, e
	}
	return count, nil
}
