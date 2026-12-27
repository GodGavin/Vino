// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build linux

package myoscore

import (
	"io"
	"os"
	"syscall"
	"unsafe"
)

type winsize struct {
	Row, Col, Xpixel, Ypixel uint16
}

// realTerminal is the Linux terminal backend for the full-screen console:
// termios raw mode on stdin, direct fd writes for the rendered frames, and
// ANSI alternate-screen/cursor control.
type realTerminal struct {
	inFd, outFd int
	orig        syscall.Termios
	raw         bool
}

func newTerminal() (Terminal, error) {
	t := &realTerminal{inFd: int(os.Stdin.Fd()), outFd: int(os.Stdout.Fd())}
	var termios syscall.Termios
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(t.inFd), uintptr(syscall.TCGETS), uintptr(unsafe.Pointer(&termios))); errno != 0 {
		return nil, errno
	}
	t.orig = termios
	return t, nil
}

func (t *realTerminal) EnterRaw() error {
	raw := t.orig
	raw.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP | syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON
	raw.Oflag &^= syscall.OPOST
	raw.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	raw.Cflag &^= syscall.CSIZE | syscall.PARENB
	raw.Cflag |= syscall.CS8
	raw.Cc[syscall.VMIN] = 1
	raw.Cc[syscall.VTIME] = 0
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(t.inFd), uintptr(syscall.TCSETS), uintptr(unsafe.Pointer(&raw))); errno != 0 {
		return errno
	}
	t.raw = true
	// alternate screen, hide cursor, clear, home
	t.writeRaw([]byte("\x1b[?1049h\x1b[?25l\x1b[2J\x1b[H"))
	return nil
}

func (t *realTerminal) LeaveRaw() {
	if t.raw {
		_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, uintptr(t.inFd), uintptr(syscall.TCSETS), uintptr(unsafe.Pointer(&t.orig)))
		t.raw = false
	}
	t.writeRaw([]byte("\x1b[?25h\x1b[?1049l"))
}

func (t *realTerminal) writeRaw(p []byte) {
	for len(p) > 0 {
		n, err := syscall.Write(t.outFd, p)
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

func (t *realTerminal) Write(p []byte) (int, error) {
	t.writeRaw(p)
	return len(p), nil
}

func (t *realTerminal) ReadInput(p []byte) (int, error) {
	for {
		n, err := syscall.Read(t.inFd, p)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return 0, err
		}
		if n == 0 {
			return 0, io.EOF
		}
		return n, nil
	}
}

func (t *realTerminal) Size() (int, int) {
	var ws winsize
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(t.outFd), uintptr(syscall.TIOCGWINSZ), uintptr(unsafe.Pointer(&ws))); errno != 0 {
		return 80, 24
	}
	if ws.Col == 0 || ws.Row == 0 {
		return 80, 24
	}
	return int(ws.Col), int(ws.Row)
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
