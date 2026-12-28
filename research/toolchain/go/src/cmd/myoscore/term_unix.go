// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build linux || darwin

package myoscore

import (
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// unixTerminal is the shared Linux/macOS terminal backend for the full-screen
// console. It switches the tty to raw mode, enables xterm SGR mouse reporting
// (mode 1000 + 1006) and the alternate screen, and parses the input byte
// stream into key / mouse / resize events.
type unixTerminal struct {
	inFd, outFd int
	orig        syscall.Termios
	raw         bool
	buf         []byte
	pending     []Event
	pasteMode   bool
	pasteBuf    []byte
}

func newTerminal() (Terminal, error) {
	t := &unixTerminal{inFd: int(os.Stdin.Fd()), outFd: int(os.Stdout.Fd())}
	tio, err := ioctlGetTermios(t.inFd)
	if err != nil {
		return nil, err
	}
	t.orig = tio
	return t, nil
}

func (t *unixTerminal) EnterRaw() error {
	raw := t.orig
	raw.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP | syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON
	raw.Oflag &^= syscall.OPOST
	raw.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	raw.Cflag &^= syscall.CSIZE | syscall.PARENB
	raw.Cflag |= syscall.CS8
	raw.Cc[syscall.VMIN] = 1
	raw.Cc[syscall.VTIME] = 0
	if err := ioctlSetTermios(t.inFd, &raw); err != nil {
		return err
	}
	t.raw = true
	// alternate screen, hide cursor, enable SGR mouse reporting, clear, home
	t.writeRaw([]byte("\x1b[?1049h\x1b[?25l\x1b[?1000h\x1b[?1002h\x1b[?1006h\x1b[?2004h\x1b[2J\x1b[H"))
	return nil
}

func (t *unixTerminal) LeaveRaw() {
	if t.raw {
		_ = ioctlSetTermios(t.inFd, &t.orig)
		t.raw = false
	}
	t.writeRaw([]byte("\x1b[?2004l\x1b[?1006l\x1b[?1002l\x1b[?1000l\x1b[?25h\x1b[?1049l"))
}

func (t *unixTerminal) writeRaw(p []byte) {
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

func (t *unixTerminal) Write(p []byte) (int, error) {
	t.writeRaw(p)
	return len(p), nil
}

func (t *unixTerminal) Size() (int, int) {
	cols, rows, ok := terminalSize(t.outFd)
	if !ok || cols <= 0 || rows <= 0 {
		return 100, 30
	}
	return cols, rows
}

// ReadEvents implements Terminal: it blocks until at least one event is ready.
func (t *unixTerminal) ReadEvents(dst []Event) (int, error) {
	for len(t.pending) == 0 {
		if err := t.fill(); err != nil {
			return 0, err
		}
	}
	n := 0
	for n < len(dst) && len(t.pending) > 0 {
		dst[n] = t.pending[0]
		t.pending = t.pending[1:]
		n++
	}
	return n, nil
}

// fill reads more bytes and parses complete events into t.pending.
func (t *unixTerminal) fill() error {
	for {
		for len(t.buf) > 0 {
			ev, used := t.parseOne(t.buf)
			if ev != nil {
				t.buf = t.buf[used:]
				t.pending = append(t.pending, *ev)
				// Take any further complete events already buffered.
				continue
			}
			if used > 0 {
				t.buf = t.buf[used:]
				continue
			}
			// Incomplete escape sequence: give the rest a short window to
			// arrive; a lone ESC is delivered as the Escape key.
			if len(t.pending) > 0 {
				return nil
			}
			if fdReadable(t.inFd, 25) {
				var tmp [256]byte
				n, err := syscall.Read(t.inFd, tmp[:])
				if err == syscall.EINTR {
					continue
				}
				if err != nil {
					return err
				}
				if n == 0 {
					return io.EOF
				}
				t.buf = append(t.buf, tmp[:n]...)
				continue
			}
			escEv := Event{Kind: EvKey, Key: []byte{t.buf[0]}}
			t.buf = t.buf[1:]
			t.pending = append(t.pending, escEv)
			return nil
		}
		if len(t.pending) > 0 {
			return nil
		}
		var tmp [256]byte
		n, err := syscall.Read(t.inFd, tmp[:])
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.EOF
		}
		t.buf = append(t.buf, tmp[:n]...)
	}
}

// parseOne parses one event from the front of b. It returns:
//   - ev != nil: an event was decoded, consuming used bytes;
//   - ev == nil && used > 0: bytes consumed without an event (mouse motion);
//   - ev == nil && used == 0: more bytes are needed to decode.
func (t *unixTerminal) parseOne(b []byte) (*Event, int) {
	if len(b) == 0 {
		return nil, 0
	}
	// Bracketed paste (enabled with ?2004h): gather pasted text until the
	// end marker and deliver it as one EvPaste event.
	const pasteStart, pasteEnd = "\x1b[200~", "\x1b[201~"
	if t.pasteMode || (len(b) >= len(pasteStart) && string(b[:len(pasteStart)]) == pasteStart) {
		if !t.pasteMode {
			t.pasteMode = true
			b = b[len(pasteStart):]
			if i := strings.Index(string(b), pasteEnd); i >= 0 {
				text := string(t.pasteBuf) + string(b[:i])
				t.pasteBuf = nil
				t.pasteMode = false
				return &Event{Kind: EvPaste, Text: text}, len(pasteStart) + i + len(pasteEnd)
			}
			t.pasteBuf = append(t.pasteBuf, b...)
			return nil, len(pasteStart) + len(b)
		}
		if i := strings.Index(string(b), pasteEnd); i >= 0 {
			text := string(t.pasteBuf) + string(b[:i])
			t.pasteBuf = nil
			t.pasteMode = false
			return &Event{Kind: EvPaste, Text: text}, i + len(pasteEnd)
		}
		t.pasteBuf = append(t.pasteBuf, b...)
		return nil, len(b)
	}
	if b[0] == 0x1b && len(b) < len(pasteStart) && strings.HasPrefix(pasteStart, string(b)) {
		// Possibly the beginning of a bracketed-paste start marker.
		return nil, 0
	}
	if b[0] != 0x1b {
		if b[0] < 0x80 {
			return &Event{Kind: EvKey, Key: []byte{b[0]}}, 1
		}
		n := utf8SeqLen(b[0])
		if len(b) < n {
			return nil, 0
		}
		return &Event{Kind: EvKey, Key: append([]byte(nil), b[:n]...)}, n
	}
	if len(b) == 1 {
		return nil, 0
	}
	switch b[1] {
	case '[':
		if len(b) >= 3 && b[2] == '<' {
			i := 3
			for i < len(b) && b[i] != 'M' && b[i] != 'm' {
				i++
			}
			if i >= len(b) {
				if len(b) > 40 {
					return &Event{Kind: EvKey, Key: []byte{0x1b}}, 1
				}
				return nil, 0
			}
			if mev, emit, ok := parseSGRMouse(string(b[3:i]), b[i] == 'M'); ok {
				if !emit {
					return nil, i + 1
				}
				return &Event{Kind: EvMouse, Mouse: mev}, i + 1
			}
			return &Event{Kind: EvKey, Key: append([]byte(nil), b[:i+1]...)}, i + 1
		}
		i := 2
		for i < len(b) && b[i] >= 0x20 && b[i] <= 0x3f {
			i++
		}
		if i >= len(b) {
			if len(b) > 24 {
				return &Event{Kind: EvKey, Key: []byte{0x1b}}, 1
			}
			return nil, 0
		}
		seq := append([]byte(nil), b[:i+1]...)
		switch string(seq) {
		case "\x1b[2;2~", "\x1b[2~": // Shift+Insert / Insert: paste
			return &Event{Kind: EvKey, Key: []byte(keyPaste)}, len(seq)
		case "\x1b[2;5~": // Ctrl+Insert: copy
			return &Event{Kind: EvKey, Key: []byte(keyCopy)}, len(seq)
		}
		return &Event{Kind: EvKey, Key: seq}, len(seq)
	case 'O':
		if len(b) < 3 {
			return nil, 0
		}
		return &Event{Kind: EvKey, Key: append([]byte(nil), b[:3]...)}, 3
	default:
		// ESC + byte: Alt+key; pass both through.
		return &Event{Kind: EvKey, Key: append([]byte(nil), b[:2]...)}, 2
	}
}

// parseSGRMouse parses the body of an xterm SGR mouse report
// ("<button>;<col>;<row>") and its final byte (press = 'M'). It reports
// emit=false for events that are parsed but ignored (motion, releases of
// non-button events).
func parseSGRMouse(body string, press bool) (mev MouseEvent, emit bool, ok bool) {
	parts := strings.Split(body, ";")
	if len(parts) != 3 {
		return mev, false, false
	}
	code, err1 := strconv.Atoi(parts[0])
	x, err2 := strconv.Atoi(parts[1])
	y, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || x <= 0 || y <= 0 {
		return mev, false, false
	}
	mev.X = x - 1
	mev.Y = y - 1
	switch {
	case code&64 != 0:
		// Wheel: only the press event matters.
		if !press {
			return mev, false, true
		}
		if code&1 == 0 {
			mev.Action = MouseWheelUp
		} else {
			mev.Action = MouseWheelDown
		}
		return mev, true, true
	case code&32 != 0:
		// Motion while a button is held (mode 1002): report a drag so the UI
		// can move pane dividers. Motion with no button (code 35) is ignored.
		btn := code & 3
		if btn == 3 {
			return mev, false, true
		}
		mev.Button = btn
		mev.Action = MouseDrag
		return mev, true, true
	default:
		mev.Button = code & 3
		if press {
			mev.Action = MousePress
		} else {
			mev.Action = MouseRelease
		}
		return mev, true, true
	}
}
