// Package procwin is the compile-time API of the platform module myos/siloplat/procwin.
package procwin

func CanCollectProcess() bool { return false }

func OpenProcess(pid int) (uintptr, error) { return 0, nil }

func CloseHandle(h uintptr) {}

func ProcessTimes(h uintptr) (startNs, kernelNs, userNs int64, err error) { return 0, 0, 0, nil }

func ProcessMemory(h uintptr) (workingSet, privateUsage uint64, err error) { return 0, 0, nil }

func ProcessHandleCount(h uintptr) (uint32, error) { return 0, nil }