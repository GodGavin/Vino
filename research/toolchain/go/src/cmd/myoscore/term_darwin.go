// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build darwin

package myoscore

import (
	"os"
	"syscall"
	"unsafe"
)

type winsize struct {
	Row, Col, Xpixel, Ypixel uint16
}

func ioctlGetTermios(fd int) (syscall.Termios, error) {
	var tio syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), uintptr(syscall.TIOCGETA), uintptr(unsafe.Pointer(&tio)))
	if errno != 0 {
		return tio, errno
	}
	return tio, nil
}

func ioctlSetTermios(fd int, tio *syscall.Termios) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), uintptr(syscall.TIOCSETA), uintptr(unsafe.Pointer(tio)))
	if errno != 0 {
		return errno
	}
	return nil
}

func terminalSize(fd int) (int, int, bool) {
	var ws winsize
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), uintptr(syscall.TIOCGWINSZ), uintptr(unsafe.Pointer(&ws)))
	if errno != 0 || ws.Col == 0 || ws.Row == 0 {
		return 0, 0, false
	}
	return int(ws.Col), int(ws.Row), true
}

// fdReadable reports whether fd becomes readable within ms milliseconds.
func fdReadable(fd, ms int) bool {
	var set syscall.FdSet
	set.Bits[fd/32] |= 1 << (uint(fd) % 32)
	tv := syscall.Timeval{Sec: int64(ms / 1000), Usec: int32((ms % 1000) * 1000)}
	n, _ := syscall.Select(fd+1, &set, nil, nil, &tv)
	return n > 0
}

// rawWriteFile writes p to f's fd directly, bypassing os.MyOSStdioHook.
func rawWriteFile(f *os.File, p []byte) {
	fd := int(f.Fd())
	for len(p) > 0 {
		n, err := syscall.Write(fd, p)
		if err != nil {
			if err == syscall.EINTR {
				continue
			}
			return
		}
		if n <= 0 {
			return
		}
		p = p[n:]
	}
}
