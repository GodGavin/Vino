// Package termwin exposes the Windows console calls used by the terminal
// implementations of golang.org/x/term and charmbracelet/x/term.
package termwin

import "golang.org/x/sys/windows"

func IsTerminal(fd uintptr) bool {
	var st uint32
	return windows.GetConsoleMode(windows.Handle(fd), &st) == nil
}

func GetMode(fd uintptr) (uint32, error) {
	var st uint32
	err := windows.GetConsoleMode(windows.Handle(fd), &st)
	return st, err
}

func SetMode(fd uintptr, mode uint32) error {
	return windows.SetConsoleMode(windows.Handle(fd), mode)
}

// RawMode applies the upstream makeRaw transformation to a console mode.
func RawMode(mode uint32) uint32 {
	raw := mode &^ (windows.ENABLE_ECHO_INPUT | windows.ENABLE_PROCESSED_INPUT | windows.ENABLE_LINE_INPUT)
	raw |= windows.ENABLE_VIRTUAL_TERMINAL_INPUT
	return raw
}

// PasswordMode applies the upstream readPassword mode transformation.
func PasswordMode(mode uint32) uint32 {
	m := mode &^ (windows.ENABLE_ECHO_INPUT | windows.ENABLE_LINE_INPUT)
	m |= windows.ENABLE_PROCESSED_OUTPUT | windows.ENABLE_PROCESSED_INPUT
	return m
}

func Size(fd uintptr) (width, height int, err error) {
	var info windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(windows.Handle(fd), &info); err != nil {
		return 0, 0, err
	}
	return int(info.Window.Right - info.Window.Left + 1), int(info.Window.Bottom - info.Window.Top + 1), nil
}

// DuplicateHandle duplicates the console handle for reading a password line.
func DuplicateHandle(fd uintptr) (uintptr, error) {
	var h windows.Handle
	p, _ := windows.GetCurrentProcess()
	if err := windows.DuplicateHandle(p, windows.Handle(fd), p, &h, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
		return 0, err
	}
	return uintptr(h), nil
}

// EnableVTProcessing is windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING.
const EnableVTProcessing = uint32(windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)

// EnableVTInput is windows.ENABLE_VIRTUAL_TERMINAL_INPUT.
const EnableVTInput = uint32(windows.ENABLE_VIRTUAL_TERMINAL_INPUT)

// RtlGetNtVersionNumbers returns the NT version (major, minor, build).
func RtlGetNtVersionNumbers() (major, minor, build uint32) {
	return windows.RtlGetNtVersionNumbers()
}

// StdOutputHandle returns the STD_OUTPUT_HANDLE.
func StdOutputHandle() (uintptr, error) {
	h, err := windows.GetStdHandle(windows.STD_OUTPUT_HANDLE)
	return uintptr(h), err
}
