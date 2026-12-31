// Package cupwin exposes the Windows console calls used by cupwriter's Windows
// writer (console info, fill console output, cursor positioning).
package cupwin

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32                       = windows.NewLazySystemDLL("kernel32.dll")
	procSetConsoleCursorPosition   = kernel32.NewProc("SetConsoleCursorPosition")
	procFillConsoleOutputCharacter = kernel32.NewProc("FillConsoleOutputCharacterA")
)

// ConsoleInfo returns the console cursor position and buffer width.
func ConsoleInfo(fd int) (cursorX, cursorY, sizeX int16, err error) {
	var info windows.ConsoleScreenBufferInfo
	if err = windows.GetConsoleScreenBufferInfo(windows.Handle(fd), &info); err != nil {
		return 0, 0, 0, err
	}
	return info.CursorPosition.X, info.CursorPosition.Y, info.Size.X, nil
}

// FillConsole fills n characters from the current cursor position.
func FillConsole(fd int, n int) (written int, err error) {
	var wr uint32
	r1, _, e := procFillConsoleOutputCharacter.Call(
		uintptr(fd),
		uintptr(byte(' ')),
		uintptr(n),
		uintptr(unsafe.Pointer(&wr)),
	)
	if r1 == 0 {
		return 0, e
	}
	return int(wr), nil
}

// SetCursorPos positions the console cursor.
func SetCursorPos(fd int, x, y int16) error {
	r1, _, e := procSetConsoleCursorPosition.Call(
		uintptr(fd),
		uintptr(uint32(uint16(y))<<16|uint32(uint16(x))),
	)
	if r1 == 0 {
		return e
	}
	return nil
}

// Size returns the console window size (width = Right-Left, height = Bottom-Top+1).
func Size(fd int) (width, height int, err error) {
	var info windows.ConsoleScreenBufferInfo
	if err = windows.GetConsoleScreenBufferInfo(windows.Handle(fd), &info); err != nil {
		return 0, 0, err
	}
	return int(info.Window.Right - info.Window.Left), int(info.Window.Bottom - info.Window.Top + 1), nil
}

func IsTerminal(fd int) bool {
	var st uint32
	return windows.GetConsoleMode(windows.Handle(fd), &st) == nil
}
