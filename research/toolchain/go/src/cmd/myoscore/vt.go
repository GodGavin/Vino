// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package myoscore

import (
	"io"
	"os"
	"runtime"
	"sync"
	"unsafe"
)

// ModuleExitPanic is the sentinel panic value raised by the host loader's
// os.MyOSExitHook when module code calls os.Exit (directly or through
// log.Fatal). The module-call wrapper recovers it and reports the request
// instead of letting module code terminate the host process.
type ModuleExitPanic struct {
	Code int
}

const vtMaxLines = 400

// moduleVT is one module generation's own virtual terminal: an independent
// input queue and output line buffer. Each module generation has its own VT,
// so modules never share terminal I/O: a module reading os.Stdin only consumes
// bytes sent to its own VT, and its os.Stdout/os.Stderr writes only reach its
// own VT. The management console is a separate sink.
type moduleVT struct {
	id   uint64
	mu   sync.Mutex
	cond *sync.Cond

	in  []byte // pending input bytes for the module
	eof bool   // input closed: reads drain in, then return io.EOF

	lines   []string // completed output lines (oldest first, ring capped)
	partial []byte   // output after the last newline

	onLine  func(id uint64, line string) // line-mode prefix printer (nil in TUI)
	changed func()                       // wakes the full-screen renderer
}

func newModuleVT(id uint64, onLine func(uint64, string), changed func()) *moduleVT {
	v := &moduleVT{id: id, onLine: onLine, changed: changed}
	v.cond = sync.NewCond(&v.mu)
	return v
}

// Write appends module terminal output. Bytes are split into lines at '\n';
// a trailing '\r' is dropped so CRLF output renders cleanly. Completed lines
// are stored for the pane/line printer; a partial line is kept for the pane
// and emitted as a line when FlushPartial runs (module finish).
func (v *moduleVT) Write(p []byte) {
	v.mu.Lock()
	v.partial = append(v.partial, p...)
	var done []string
	for {
		i := -1
		for k, c := range v.partial {
			if c == '\n' {
				i = k
				break
			}
		}
		if i < 0 {
			break
		}
		line := string(v.partial[:i])
		v.partial = v.partial[i+1:]
		if n := len(line); n > 0 && line[n-1] == '\r' {
			line = line[:n-1]
		}
		done = append(done, line)
		v.lines = append(v.lines, line)
	}
	if len(v.lines) > vtMaxLines {
		v.lines = append([]string(nil), v.lines[len(v.lines)-vtMaxLines:]...)
	}
	onLine, changed := v.onLine, v.changed
	v.mu.Unlock()
	if onLine != nil {
		for _, line := range done {
			onLine(v.id, line)
		}
	}
	if changed != nil && len(done) > 0 {
		changed()
	}
}

// FlushPartial emits a pending partial line (no trailing newline) as a line.
// It is called when the module run finishes so prompts/text are not lost.
func (v *moduleVT) FlushPartial() {
	v.mu.Lock()
	if len(v.partial) == 0 {
		v.mu.Unlock()
		return
	}
	line := string(v.partial)
	v.partial = nil
	if n := len(line); n > 0 && line[n-1] == '\r' {
		line = line[:n-1]
	}
	v.lines = append(v.lines, line)
	if len(v.lines) > vtMaxLines {
		v.lines = append([]string(nil), v.lines[len(v.lines)-vtMaxLines:]...)
	}
	onLine, changed := v.onLine, v.changed
	v.mu.Unlock()
	if onLine != nil {
		onLine(v.id, line)
	}
	if changed != nil {
		changed()
	}
}

// Read consumes bytes fed to this module's stdin. It blocks until input is
// available or the input is closed; after CloseInput it drains the queue and
// then returns io.EOF, matching a terminal's end-of-file.
func (v *moduleVT) Read(p []byte) (int, error) {
	v.mu.Lock()
	for len(v.in) == 0 && !v.eof {
		v.cond.Wait()
	}
	if len(v.in) == 0 {
		v.mu.Unlock()
		return 0, io.EOF
	}
	n := copy(p, v.in)
	v.in = v.in[n:]
	v.mu.Unlock()
	return n, nil
}

// Feed appends bytes to the module's stdin queue (console `input` command or
// keyboard bytes routed to the focused module pane).
func (v *moduleVT) Feed(p []byte) {
	if len(p) == 0 {
		return
	}
	v.mu.Lock()
	if !v.eof {
		v.in = append(v.in, p...)
		v.cond.Broadcast()
	}
	v.mu.Unlock()
}

// CloseInput marks the module's stdin as closed (EOF after queued bytes).
func (v *moduleVT) CloseInput() {
	v.mu.Lock()
	v.eof = true
	v.cond.Broadcast()
	v.mu.Unlock()
}

// Snapshot returns a copy of the output lines and the current partial line for
// the full-screen renderer.
func (v *moduleVT) Snapshot() ([]string, string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	lines := append([]string(nil), v.lines...)
	return lines, string(v.partial)
}

// stdinPending reports how many input bytes are queued (diagnostics/tests).
func (v *moduleVT) stdinPending() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.in)
}

// ---------------- stdio hook ----------------

var (
	activeMu         sync.RWMutex
	activeManager    *Manager
	stdioCaptureHost = true // host writes go to the console pane while a TUI is active
)

// setStdioCaptureHost controls whether host (non-module) writes on os.Stdout /
// os.Stderr are routed into the full-screen console pane. Unit tests disable it
// so that testing's own output (including failure messages) goes to the real
// stdout while a fake TUI is still attached.
func setStdioCaptureHost(on bool) {
	activeMu.Lock()
	stdioCaptureHost = on
	activeMu.Unlock()
}

// InstallStdioHook installs the os.MyOSStdioHook that routes a module
// goroutine's os.Stdin/os.Stdout/os.Stderr to that module's own virtual
// terminal (and, in the full-screen console, host writes to the console pane).
// Host loaders call it once at startup. When no console is active (scripted
// conformance test modes) the hook is a no-op and plain os stdio is used.
func InstallStdioHook() {
	os.MyOSStdioHook = stdioHook
}

func setActiveManager(m *Manager) {
	activeMu.Lock()
	activeManager = m
	activeMu.Unlock()
}

// stdioHook is called by os.File.read/write (os/file_posix.go) for reads on
// os.Stdin and writes on os.Stdout/os.Stderr. which is 0 for stdin, 1 for
// stdout, 2 for stderr; buf is the uintptr-encoded address of the n-byte buffer
// (a uintptr so that escape analysis in the os package stays exactly as
// upstream; see file_posix.go). The bytes are copied synchronously before
// returning.
func stdioHook(which int, buf uintptr, n int, write bool) (int, error, bool) {
	activeMu.RLock()
	m := activeManager
	activeMu.RUnlock()
	if m == nil || n <= 0 {
		return 0, nil, false
	}
	if (which == 0) == write {
		// reads from stdin, writes to stdout/stderr only
		return 0, nil, false
	}
	b := unsafe.Slice((*byte)(unsafe.Pointer(buf)), n)
	// Module goroutine (tagged by the console while it runs module code): its
	// terminal I/O belongs to that generation's own VT.
	if id := runtime.MyOSCurrentModule(); id != 0 {
		vt := m.vtOf(uint64(id))
		if vt == nil {
			return 0, nil, false
		}
		if write {
			vt.Write(b)
			return n, nil, true
		}
		rn, err := vt.Read(b)
		return rn, err, true
	}
	// Host goroutine: in the full-screen console, host prints go to the
	// management console pane (the renderer owns the real terminal).
	activeMu.RLock()
	capture := stdioCaptureHost
	activeMu.RUnlock()
	if capture && write {
		if tui := m.getTUI(); tui != nil {
			tui.appendConsoleBytes(b)
			return n, nil, true
		}
	}
	return 0, nil, false
}
