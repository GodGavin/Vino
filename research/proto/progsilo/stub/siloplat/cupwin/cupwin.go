// Package cupwin is the compile-time API of the platform module myos/siloplat/cupwin.
package cupwin

func ConsoleInfo(fd int) (cursorX, cursorY, sizeX int16, err error) { return 0, 0, 0, nil }

func FillConsole(fd int, n int) (written int, err error) { return 0, nil }

func SetCursorPos(fd int, x, y int16) error { return nil }

func Size(fd int) (width, height int, err error) { return 0, 0, nil }

func IsTerminal(fd int) bool { return false }