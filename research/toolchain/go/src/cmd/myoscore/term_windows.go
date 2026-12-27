// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build windows

package myoscore

import (
	"errors"
	"io"
	"os"
	"syscall"
	"unsafe"
)

var (
	kernel32                       = syscall.NewLazyDLL("kernel32.dll")
	procSetConsoleMode             = kernel32.NewProc("SetConsoleMode")
	procGetConsoleScreenBufferInfo = kernel32.NewProc("GetConsoleScreenBufferInfo")
)

const (
	enableProcessedInput            = 0x0001
	enableLineInput                 = 0x0002
	enableEchoInput                 = 0x0004
	enableWindowInput               = 0x0008
	enableMouseInput                = 0x0010
	enableProcessedOutput           = 0x0001
	enableVirtualTerminalProcessing = 0x0004
	enableVirtualTerminalInput      = 0x0200
)

type coord struct{ X, Y int16 }
type smallRect struct{ Left, Top, Right, Bottom int16 }
type consoleScreenBufferInfo struct {
	Size              coord
	CursorPosition    coord
	Attributes        uint16
	Window            smallRect
	MaximumWindowSize coord
}

// realTerminal is the Windows console backend for the full-screen console:
// raw console input (line input/echo/processed input off), VT output
// processing, and ANSI alternate-screen/cursor control.
type realTerminal struct {
	inH, outH       syscall.Handle
	origIn, origOut uint32
	raw             bool
}

func newTerminal() (Terminal, error) {
	inH := syscall.Handle(os.Stdin.Fd())
	outH := syscall.Handle(os.Stdout.Fd())
	var inMode, outMode uint32
	if err := syscall.GetConsoleMode(inH, &inMode); err != nil {
		return nil, err
	}
	if err := syscall.GetConsoleMode(outH, &outMode); err != nil {
		return nil, err
	}
	return &realTerminal{inH: inH, outH: outH, origIn: inMode, origOut: outMode}, nil
}

func setConsoleMode(h syscall.Handle, mode uint32) error {
	r1, _, e1 := procSetConsoleMode.Call(uintptr(h), uintptr(mode))
	if r1 == 0 {
		if e1 != syscall.Errno(0) {
			return e1
		}
		return errors.New("SetConsoleMode failed")
	}
	return nil
}

func (t *realTerminal) EnterRaw() error {
	newIn := t.origIn &^ (enableLineInput | enableEchoInput | enableProcessedInput | enableWindowInput | enableMouseInput)
	if err := setConsoleMode(t.inH, newIn|enableVirtualTerminalInput); err != nil {
		// Older conhost may reject VT input; keyboard bytes still arrive in
		// raw mode without it.
		if err2 := setConsoleMode(t.inH, newIn); err2 != nil {
			return err2
		}
	}
	newOut := t.origOut | enableProcessedOutput | enableVirtualTerminalProcessing
	if err := setConsoleMode(t.outH, newOut); err != nil {
		return err
	}
	t.raw = true
	_, _ = t.Write([]byte("\x1b[?1049h\x1b[?25l\x1b[2J\x1b[H"))
	return nil
}

func (t *realTerminal) LeaveRaw() {
	if t.raw {
		_, _ = t.Write([]byte("\x1b[?25h\x1b[?1049l"))
		_ = setConsoleMode(t.inH, t.origIn)
		_ = setConsoleMode(t.outH, t.origOut)
		t.raw = false
	}
}

func (t *realTerminal) Write(p []byte) (int, error) {
	total := 0
	for len(p) > 0 {
		n, err := syscall.Write(t.outH, p)
		if err != nil {
			return total, err
		}
		if n <= 0 {
			return total, io.ErrShortWrite
		}
		total += n
		p = p[n:]
	}
	return total, nil
}

func (t *realTerminal) ReadInput(p []byte) (int, error) {
	for {
		n, err := syscall.Read(t.inH, p)
		if err != nil {
			if err == syscall.EINTR {
				continue
			}
			return 0, err
		}
		if n == 0 {
			return 0, io.EOF
		}
		return n, nil
	}
}

func (t *realTerminal) Size() (int, int) {
	var info consoleScreenBufferInfo
	r1, _, _ := procGetConsoleScreenBufferInfo.Call(uintptr(t.outH), uintptr(unsafe.Pointer(&info)))
	if r1 == 0 {
		return 80, 24
	}
	w := int(info.Window.Right-info.Window.Left) + 1
	h := int(info.Window.Bottom-info.Window.Top) + 1
	if w <= 0 || h <= 0 {
		return 80, 24
	}
	return w, h
}

// rawWriteFile writes p to f's handle directly, bypassing os.MyOSStdioHook.
func rawWriteFile(f *os.File, p []byte) {
	h := syscall.Handle(f.Fd())
	for len(p) > 0 {
		n, err := syscall.Write(h, p)
		if err != nil {
			return
		}
		if n <= 0 {
			return
		}
		p = p[n:]
	}
}
