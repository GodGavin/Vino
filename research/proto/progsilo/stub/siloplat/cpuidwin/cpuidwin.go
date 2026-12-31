// Package cpuidwin is the compile-time API of the platform module myos/siloplat/cpuidwin.
package cpuidwin

func ActiveProcessorGroupCount() uintptr { return 0 }

func CurrentProcess() uintptr { return 0 }

func ProcessAffinityMask(proc uintptr) (procMask, sysMask uintptr, ok bool) { return 0, 0, false }

func CurrentThread() uintptr { return 0 }

func SetThreadAffinityMask(th, mask uintptr) uintptr { return 0 }

func CurrentProcessorNumber() uint32 { return 0 }