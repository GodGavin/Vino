// Package sfpfake is the Windows "fake file info Sys()" implementation
// (verbatim from pkg/sftp/request_windows.go).
package sfpfake

import "syscall"

func FakeFileInfoSys() any {
	return syscall.Win32FileAttributeData{}
}
