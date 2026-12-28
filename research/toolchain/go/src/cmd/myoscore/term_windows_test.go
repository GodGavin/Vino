// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build windows

package myoscore

import (
	"testing"
	"unsafe"
)

// wheelRecord builds a MOUSE_WHEELED INPUT_RECORD. Real Windows consoles put
// the signed wheel delta in the HIGH WORD of dwButtonState; the low word holds
// the button bits (0 for a wheel event).
func wheelRecord(x, y int16, buttonState, controlKeyState, flags uint32) *inputRecord {
	rec := &inputRecord{EventType: mouseEventType}
	m := (*mouseEventRecord)(unsafe.Pointer(&rec.Event[0]))
	m.MousePosition = coord{x, y}
	m.ButtonState = buttonState
	m.ControlKeyState = controlKeyState
	m.EventFlags = flags
	return rec
}

// TestWindowsWheelDeltaUsesButtonStateHighWord is the regression test for the
// "wheel scrolls once and then gets stuck" bug: the delta used to be read from
// the high word of dwControlKeyState (which real hardware leaves 0), so every
// wheel event - including wheel-down - became "scroll up" and the pane could
// never scroll back down. Both directions must keep working across repeated
// events.
func TestWindowsWheelDeltaUsesButtonStateHighWord(t *testing.T) {
	rt := &realTerminal{}
	up := rt.translate(wheelRecord(20, 15, uint32(120)<<16, 0, mouseWheeled))
	if len(up) != 1 || up[0].Kind != EvMouse || up[0].Mouse.Action != MouseWheelUp {
		t.Fatalf("wheel +120 in ButtonState high word = %+v, want one MouseWheelUp", up)
	}
	if up[0].Mouse.X != 20 || up[0].Mouse.Y != 15 {
		t.Errorf("wheel coords = (%d,%d), want (20,15)", up[0].Mouse.X, up[0].Mouse.Y)
	}
	down := rt.translate(wheelRecord(20, 15, 0xFF88<<16, 0, mouseWheeled))
	if len(down) != 1 || down[0].Kind != EvMouse || down[0].Mouse.Action != MouseWheelDown {
		t.Fatalf("wheel -120 in ButtonState high word = %+v, want one MouseWheelDown", down)
	}
	// Alternate up/down repeatedly: each event must produce the right action and
	// no state may swallow later wheel events.
	for i := 0; i < 8; i++ {
		evs := rt.translate(wheelRecord(20, 15, uint32(120)<<16, 0, mouseWheeled))
		if len(evs) != 1 || evs[0].Mouse.Action != MouseWheelUp {
			t.Fatalf("cycle %d up = %+v, want up", i, evs)
		}
		evs = rt.translate(wheelRecord(20, 15, 0xFF88<<16, 0, mouseWheeled))
		if len(evs) != 1 || evs[0].Mouse.Action != MouseWheelDown {
			t.Fatalf("cycle %d down = %+v, want down", i, evs)
		}
	}
	// Small deltas (precision touchpads / smooth scrolling) keep their sign.
	if evs := rt.translate(wheelRecord(20, 15, uint32(30)<<16, 0, mouseWheeled)); len(evs) != 1 || evs[0].Mouse.Action != MouseWheelUp {
		t.Fatalf("small up delta = %+v, want up", evs)
	}
	if evs := rt.translate(wheelRecord(20, 15, 0xFFE2<<16, 0, mouseWheeled)); len(evs) != 1 || evs[0].Mouse.Action != MouseWheelDown {
		t.Fatalf("small down delta = %+v, want down", evs)
	}
	// Legacy fallback: a delta in the high word of dwControlKeyState still works
	// for old injection scripts.
	if evs := rt.translate(wheelRecord(20, 15, 0, 0xFF88<<16, mouseWheeled)); len(evs) != 1 || evs[0].Mouse.Action != MouseWheelDown {
		t.Fatalf("legacy ControlKeyState delta = %+v, want down", evs)
	}
}

// TestWindowsButtonBitsIgnoreWheelHighWord checks that the wheel delta in the
// high word of dwButtonState is not mistaken for button presses/releases and
// that ordinary press/drag/release still translate.
func TestWindowsButtonBitsIgnoreWheelHighWord(t *testing.T) {
	rt := &realTerminal{}
	if evs := rt.translate(wheelRecord(20, 15, uint32(120)<<16, 0, mouseWheeled)); len(evs) != 1 || evs[0].Mouse.Action != MouseWheelUp {
		t.Fatalf("wheel event = %+v, want wheel up only", evs)
	}
	if rt.lastButtons != 0 {
		t.Fatalf("wheel event changed lastButtons to %#x, want 0", rt.lastButtons)
	}
	if evs := rt.translate(wheelRecord(20, 15, fromLeft1st, 0, 0)); len(evs) != 1 || evs[0].Kind != EvMouse || evs[0].Mouse.Action != MousePress {
		t.Fatalf("press = %+v, want MousePress", evs)
	}
	if evs := rt.translate(wheelRecord(22, 15, fromLeft1st, 0, mouseMoved)); len(evs) != 1 || evs[0].Mouse.Action != MouseDrag {
		t.Fatalf("drag = %+v, want MouseDrag", evs)
	}
	if evs := rt.translate(wheelRecord(22, 15, 0, 0, 0)); len(evs) != 1 || evs[0].Mouse.Action != MouseRelease {
		t.Fatalf("release = %+v, want MouseRelease", evs)
	}
}
