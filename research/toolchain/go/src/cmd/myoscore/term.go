// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package myoscore

// EventKind is the kind of an input event delivered by a Terminal.
type EventKind uint8

const (
	// EvKey is a key press. Event.Key holds the canonical bytes: a UTF-8 rune
	// for a printable key, a control byte (Ctrl+C = 0x03, Ctrl+D = 0x04, ...),
	// '\r' for Enter, '\t' for Tab, or an ANSI escape sequence for special
	// keys (arrow keys = "\x1b[A", Delete = "\x1b[3~", ...).
	EvKey EventKind = iota
	// EvMouse is a mouse press/release/wheel event with 0-based cell coords.
	EvMouse
	// EvResize means the terminal size changed; the UI re-reads Size().
	EvResize
	// EvPaste carries pasted text (bracketed paste on unix terminals); the
	// UI inserts it into the console input line or feeds it to the focused
	// module's stdin.
	EvPaste
)

// MouseAction is the kind of mouse event.
type MouseAction uint8

const (
	MousePress MouseAction = iota
	MouseRelease
	MouseWheelUp
	MouseWheelDown
	// MouseDrag is mouse motion while a button is held (used to drag the
	// dividers between panes to resize them).
	MouseDrag
)

// MouseEvent is one mouse event. Button is 0 = left, 1 = middle, 2 = right for
// press/release; unused for wheel events.
type MouseEvent struct {
	Action MouseAction
	Button int
	X, Y   int // 0-based cell coordinates
}

// Event is one input event: key, mouse, resize or paste.
type Event struct {
	Kind  EventKind
	Key   []byte
	Mouse MouseEvent
	Text  string // EvPaste payload
}

// Terminal is the minimal terminal backend used by the full-screen console:
// a real OS terminal (term_unix.go + term_linux.go/term_darwin.go, or
// term_windows.go) or a scripted fake in tests.
type Terminal interface {
	// Size returns the terminal size in cells.
	Size() (cols, rows int)
	// EnterRaw switches the terminal to raw input, enables mouse reporting and
	// prepares the display (alternate screen, hidden cursor, alt-screen clear).
	EnterRaw() error
	// LeaveRaw restores the terminal state (screen, cursor, mouse, modes).
	LeaveRaw()
	// Write writes raw bytes to the terminal output.
	Write(p []byte) (int, error)
	// ReadEvents blocks until at least one event is available and fills dst.
	ReadEvents(dst []Event) (int, error)
}

// Canonical key byte strings delivered in Event.Key for EvKey.
const (
	keyEnter    = "\r"
	keyTab      = "\t"
	keyShiftTab = "\x1b[Z"
	keyBack     = "\x7f"
	keyEsc      = "\x1b"
	keyUp       = "\x1b[A"
	keyDown     = "\x1b[B"
	keyRight    = "\x1b[C"
	keyLeft     = "\x1b[D"
	keyHome     = "\x1b[H"
	keyEnd      = "\x1b[F"
	keyDelete   = "\x1b[3~"
	keyPgUp     = "\x1b[5~"
	keyPgDn     = "\x1b[6~"
	// keyCopy is Ctrl+Insert (Windows convention) or Ctrl+Shift+C: copy the
	// current text selection, or the focused pane's visible text.
	keyCopy = "\x1b[2;5~"
	// keyPaste is Ctrl+V or Shift+Insert: paste the clipboard into the console
	// input line or the focused module's stdin.
	keyPaste = "\x16"
)

// utf8SeqLen returns the length of the UTF-8 sequence starting with b, or 1
// for bytes that cannot start a valid sequence.
func utf8SeqLen(b byte) int {
	switch {
	case b < 0x80:
		return 1
	case b&0xE0 == 0xC0:
		return 2
	case b&0xF0 == 0xE0:
		return 3
	case b&0xF8 == 0xF0:
		return 4
	}
	return 1
}
