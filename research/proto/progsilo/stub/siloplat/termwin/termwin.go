// Package termwin is the compile-time API of the platform module myos/siloplat/termwin.
package termwin

func IsTerminal(fd uintptr) bool { return false }

func GetMode(fd uintptr) (uint32, error) { return 0, nil }

func SetMode(fd uintptr, mode uint32) error { return nil }

func RawMode(mode uint32) uint32 { return 0 }

func PasswordMode(mode uint32) uint32 { return 0 }

func Size(fd uintptr) (width, height int, err error) { return 0, 0, nil }

func DuplicateHandle(fd uintptr) (uintptr, error) { return 0, nil }

const EnableVTProcessing uint32 = 4

const EnableVTInput uint32 = 0x200

func RtlGetNtVersionNumbers() (major, minor, build uint32) { return 10, 0, 0 }

func StdOutputHandle() (uintptr, error) { return 0, nil }
