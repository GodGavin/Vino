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
	"unicode/utf16"
	"unsafe"
)

var (
	kernel32                       = syscall.NewLazyDLL("kernel32.dll")
	procSetConsoleMode             = kernel32.NewProc("SetConsoleMode")
	procGetConsoleScreenBufferInfo = kernel32.NewProc("GetConsoleScreenBufferInfo")
	procGetConsoleOutputCP         = kernel32.NewProc("GetConsoleOutputCP")
	procSetConsoleOutputCP         = kernel32.NewProc("SetConsoleOutputCP")
	procGetConsoleCP               = kernel32.NewProc("GetConsoleCP")
	procSetConsoleCP               = kernel32.NewProc("SetConsoleCP")
	procReadConsoleInputW          = kernel32.NewProc("ReadConsoleInputW")
)

const (
	enableProcessedInput            = 0x0001
	enableLineInput                 = 0x0002
	enableEchoInput                 = 0x0004
	enableWindowInput               = 0x0008
	enableMouseInput                = 0x0010
	enableInsertMode                = 0x0020
	enableQuickEditMode             = 0x0040
	enableExtendedFlags             = 0x0080
	enableProcessedOutput           = 0x0001
	enableVirtualTerminalProcessing = 0x0004
	cpUTF8                          = 65001
)

// Virtual key codes used for special keys.
const (
	vkBack   = 0x08
	vkTab    = 0x09
	vkReturn = 0x0D
	vkEscape = 0x1B
	vkPrior  = 0x21 // PageUp
	vkNext   = 0x22 // PageDown
	vkEnd    = 0x23
	vkHome   = 0x24
	vkLeft   = 0x25
	vkUp     = 0x26
	vkRight  = 0x27
	vkDown   = 0x28
	vkDelete = 0x2E
	vkInsert = 0x2D
)

const (
	keyEventType              = 0x0001
	mouseEventType            = 0x0002
	windowBufferSizeEventType = 0x0004

	mouseMoved     = 0x0001
	mouseWheeled   = 0x0004
	mouseHWheeled  = 0x0008
	fromLeft1st    = 0x0001
	fromLeft2nd    = 0x0004
	rightmostBtn   = 0x0002
	shiftPressed   = 0x0010
	leftAltPressed = 0x0001
	ctrlPressed    = 0x0004 | 0x0008 // RIGHT_CTRL_PRESSED | LEFT_CTRL_PRESSED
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

type keyEventRecord struct {
	KeyDown         int32
	RepeatCount     uint16
	VirtualKeyCode  uint16
	VirtualScanCode uint16
	UnicodeChar     uint16
	ControlKeyState uint32
}

type mouseEventRecord struct {
	MousePosition   coord
	ButtonState     uint32
	ControlKeyState uint32
	EventFlags      uint32
}

type windowBufferSizeRecord struct {
	Size coord
}

// inputRecord mirrors the Win32 INPUT_RECORD: a 2-byte event type, 2 bytes of
// padding, then a 16-byte event union.
type inputRecord struct {
	EventType uint16
	_         uint16
	Event     [16]byte
}

// realTerminal is the Windows console backend for the full-screen console.
//
// Input is read as console INPUT_RECORDs (ReadConsoleInputW) rather than a raw
// byte stream, so real mouse clicks, wheel events and window resizes arrive as
// structured events on both classic conhost and Windows Terminal. Output uses
// VT sequences (alternate screen, 256 colors, UTF-8 code page).
type realTerminal struct {
	inH, outH       syscall.Handle
	origIn, origOut uint32
	origInCP        uint32
	origOutCP       uint32
	cols, rows      int
	winLeft, winTop int
	lastButtons     uint32
	lastButton      int
	highSurrogate   uint16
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

// screenInfo queries the visible window size and its origin in the buffer.
func (t *realTerminal) screenInfo() (cols, rows, left, top int, ok bool) {
	var info consoleScreenBufferInfo
	r1, _, _ := procGetConsoleScreenBufferInfo.Call(uintptr(t.outH), uintptr(unsafe.Pointer(&info)))
	if r1 == 0 {
		return 0, 0, 0, 0, false
	}
	w := int(info.Window.Right-info.Window.Left) + 1
	h := int(info.Window.Bottom-info.Window.Top) + 1
	if w <= 0 || h <= 0 {
		return 0, 0, 0, 0, false
	}
	return w, h, int(info.Window.Left), int(info.Window.Top), true
}

func (t *realTerminal) refreshSize() {
	if c, r, l, tp, ok := t.screenInfo(); ok {
		t.cols, t.rows, t.winLeft, t.winTop = c, r, l, tp
	} else if t.cols == 0 {
		t.cols, t.rows = 100, 30
	}
}

func (t *realTerminal) EnterRaw() error {
	// UTF-8 console code page: the rendered frames contain box-drawing and
	// status glyphs; without this the console decodes the UTF-8 bytes with its
	// legacy code page (GBK etc.) and shows mojibake.
	r1, _, _ := procGetConsoleOutputCP.Call()
	t.origOutCP = uint32(r1)
	r2, _, _ := procGetConsoleCP.Call()
	t.origInCP = uint32(r2)
	_, _, _ = procSetConsoleOutputCP.Call(uintptr(cpUTF8))
	_, _, _ = procSetConsoleCP.Call(uintptr(cpUTF8))

	t.refreshSize()

	// Raw input with mouse + window (resize) reports; quick-edit must be off or
	// the console steals mouse clicks for text selection.
	newIn := t.origIn &^ (enableLineInput | enableEchoInput | enableProcessedInput |
		enableQuickEditMode | enableInsertMode | enableMouseInput | enableWindowInput)
	newIn |= enableMouseInput | enableWindowInput | enableExtendedFlags
	if err := setConsoleMode(t.inH, newIn); err != nil {
		return err
	}
	newOut := t.origOut | enableProcessedOutput | enableVirtualTerminalProcessing
	if err := setConsoleMode(t.outH, newOut); err != nil {
		return err
	}
	t.raw = true
	_, _ = t.Write([]byte("\x1b[?1049h\x1b[?25l\x1b[2J\x1b[H"))
	t.refreshSize()
	return nil
}

func (t *realTerminal) LeaveRaw() {
	if t.raw {
		_, _ = t.Write([]byte("\x1b[?25h\x1b[?1049l"))
		_ = setConsoleMode(t.inH, t.origIn)
		_ = setConsoleMode(t.outH, t.origOut)
		_, _, _ = procSetConsoleOutputCP.Call(uintptr(t.origOutCP))
		_, _, _ = procSetConsoleCP.Call(uintptr(t.origInCP))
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

func (t *realTerminal) Size() (int, int) {
	if t.cols > 0 && t.rows > 0 {
		return t.cols, t.rows
	}
	if c, r, l, tp, ok := t.screenInfo(); ok {
		t.cols, t.rows, t.winLeft, t.winTop = c, r, l, tp
		return c, r
	}
	return 100, 30
}

// ReadEvents implements Terminal by reading console input records until at
// least one event is produced.
func (t *realTerminal) ReadEvents(dst []Event) (int, error) {
	n := 0
	for n == 0 {
		var rec inputRecord
		var got uint32
		r1, _, e1 := procReadConsoleInputW.Call(uintptr(t.inH), uintptr(unsafe.Pointer(&rec)), 1, uintptr(unsafe.Pointer(&got)))
		if r1 == 0 {
			if e1 != syscall.Errno(0) {
				return 0, e1
			}
			return 0, errors.New("ReadConsoleInputW failed")
		}
		if got == 0 {
			continue
		}
		evs := t.translate(&rec)
		for _, ev := range evs {
			if n < len(dst) {
				dst[n] = ev
				n++
			}
		}
	}
	return n, nil
}

func mouseX(x, winLeft int) int { return x - winLeft }

// translate converts one INPUT_RECORD into zero or more Events.
func (t *realTerminal) translate(rec *inputRecord) []Event {
	switch rec.EventType {
	case keyEventType:
		k := (*keyEventRecord)(unsafe.Pointer(&rec.Event[0]))
		if k.KeyDown == 0 {
			return nil
		}
		var seq string
		switch k.VirtualKeyCode {
		case vkReturn:
			seq = keyEnter
		case vkBack:
			seq = keyBack
		case vkTab:
			if k.ControlKeyState&shiftPressed != 0 {
				seq = keyShiftTab
			} else {
				seq = keyTab
			}
		case vkEscape:
			seq = keyEsc
		case vkUp:
			seq = keyUp
		case vkDown:
			seq = keyDown
		case vkLeft:
			seq = keyLeft
		case vkRight:
			seq = keyRight
		case vkHome:
			seq = keyHome
		case vkEnd:
			seq = keyEnd
		case vkDelete:
			seq = keyDelete
		case vkInsert:
			switch {
			case k.ControlKeyState&shiftPressed != 0:
				seq = keyPaste // Shift+Insert pastes
			case k.ControlKeyState&ctrlPressed != 0:
				seq = keyCopy // Ctrl+Insert copies
			default:
				seq = keyPaste
			}
		case vkPrior:
			seq = keyPgUp
		case vkNext:
			seq = keyPgDn
		default:
			ch := k.UnicodeChar
			ctrl := k.ControlKeyState&ctrlPressed != 0
			shift := k.ControlKeyState&shiftPressed != 0
			switch {
			case ctrl && shift && (ch == 3 || ch == 'C' || ch == 'c'):
				// Ctrl+Shift+C copies the selection / focused pane.
				seq = keyCopy
			case ctrl && (ch == 'V' || ch == 'v' || ch == 0x16):
				// Ctrl+V pastes the clipboard.
				seq = keyPaste
			case ch == 0:
				return nil
			case ch >= 0xD800 && ch <= 0xDBFF:
				t.highSurrogate = ch
				return nil
			case ch >= 0xDC00 && ch <= 0xDFFF:
				if t.highSurrogate == 0 {
					return nil
				}
				r := utf16.DecodeRune(rune(t.highSurrogate), rune(ch))
				t.highSurrogate = 0
				seq = string(r)
			default:
				t.highSurrogate = 0
				seq = string(rune(ch))
			}
		}
		rep := int(k.RepeatCount)
		if rep < 1 {
			rep = 1
		}
		evs := make([]Event, 0, rep)
		for i := 0; i < rep; i++ {
			evs = append(evs, Event{Kind: EvKey, Key: []byte(seq)})
		}
		return evs
	case mouseEventType:
		m := (*mouseEventRecord)(unsafe.Pointer(&rec.Event[0]))
		x := mouseX(int(m.MousePosition.X), t.winLeft)
		y := int(m.MousePosition.Y) - t.winTop
		flags := m.EventFlags
		// Only the low 16 bits of dwButtonState are button bits; for a wheel
		// event the HIGH word carries the signed wheel delta (MSDN:
		// MOUSE_EVENT_RECORD dwButtonState). Reading the wrong field made real
		// wheel-down events look like wheel-up (delta 0), so scrolling up got
		// "stuck" at the top and could never come back down.
		buttons := m.ButtonState & 0xFFFF
		switch {
		case flags&mouseWheeled != 0:
			delta := int16(m.ButtonState >> 16)
			if delta == 0 {
				// Fallback for older scripts/drivers that put the delta in the
				// high word of dwControlKeyState instead.
				delta = int16(m.ControlKeyState >> 16)
			}
			action := MouseWheelUp
			if delta < 0 {
				action = MouseWheelDown
			}
			return []Event{{Kind: EvMouse, Mouse: MouseEvent{Action: action, X: x, Y: y}}}
		}
		// Button press/release/drag. Decide by the change in the button-state
		// bits: a new bit press, all bits cleared release, same held bits while
		// moving a drag (used to move pane dividers).
		changed := buttons &^ t.lastButtons
		if buttons != 0 && changed != 0 {
			btn := 0
			switch {
			case buttons&fromLeft1st != 0:
				btn = 0
			case buttons&fromLeft2nd != 0:
				btn = 1
			case buttons&rightmostBtn != 0:
				btn = 2
			}
			t.lastButtons = buttons
			t.lastButton = btn
			return []Event{{Kind: EvMouse, Mouse: MouseEvent{Action: MousePress, Button: btn, X: x, Y: y}}}
		}
		if buttons == 0 && t.lastButtons != 0 {
			btn := t.lastButton
			t.lastButtons = 0
			return []Event{{Kind: EvMouse, Mouse: MouseEvent{Action: MouseRelease, Button: btn, X: x, Y: y}}}
		}
		if buttons != 0 && flags&mouseMoved != 0 {
			btn := 0
			switch {
			case buttons&fromLeft1st != 0:
				btn = 0
			case buttons&fromLeft2nd != 0:
				btn = 1
			case buttons&rightmostBtn != 0:
				btn = 2
			}
			t.lastButtons = buttons
			t.lastButton = btn
			return []Event{{Kind: EvMouse, Mouse: MouseEvent{Action: MouseDrag, Button: btn, X: x, Y: y}}}
		}
		t.lastButtons = buttons
		return nil
	case windowBufferSizeEventType:
		t.refreshSize()
		return []Event{{Kind: EvResize}}
	}
	return nil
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
