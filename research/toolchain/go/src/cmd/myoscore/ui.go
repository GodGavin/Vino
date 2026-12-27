// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package myoscore

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// Terminal is the minimal terminal backend used by the full-screen console:
// a real OS terminal (term_linux.go / term_darwin.go / term_windows.go) or a
// scripted fake in tests.
type Terminal interface {
	// Size returns the terminal size in cells.
	Size() (cols, rows int)
	// EnterRaw switches the terminal to raw input and prepares the display.
	EnterRaw() error
	// LeaveRaw restores the terminal state.
	LeaveRaw()
	// Write writes raw bytes to the terminal output.
	Write(p []byte) (int, error)
	// ReadInput blocks until at least one input byte is available.
	ReadInput(p []byte) (int, error)
}

// tuiState is the full-screen console multiplexer. One terminal shows:
//
//	status line
//	management console pane (command history + prompt; keys go here when focused)
//	one pane per module generation (its own stdin/stdout/stderr)
//
// Ctrl+] cycles which pane receives keys; in the console pane bytes edit the
// management command line (Enter runs it, Ctrl+C clears it, Ctrl+D on an empty
// line exits); in a module pane bytes go to that module's own stdin (Ctrl+D
// closes that module's stdin). Console output, module output and keyboard
// input for every module are therefore fully separated, and every module's I/O
// is isolated from every other module's.
type tuiState struct {
	m    *Manager
	term Terminal

	mu             sync.Mutex
	console        []string // completed management-console lines
	consolePartial []byte
	input          []byte // management command line being edited
	focusGen       uint64 // 0 = management console, otherwise a generation id

	escState int

	cmdCh      chan string
	stopCh     chan struct{}
	stopOnce   sync.Once
	notify     chan struct{}
	renderDone chan struct{}
}

const tuiConsoleMaxLines = 2000

func newTUI(m *Manager, term Terminal) *tuiState {
	return &tuiState{
		m:      m,
		term:   term,
		cmdCh:  make(chan string, 16),
		stopCh: make(chan struct{}),
		notify: make(chan struct{}, 1),
	}
}

func (t *tuiState) notifyRender() {
	select {
	case t.notify <- struct{}{}:
	default:
	}
}

// appendConsoleBytes appends host/console output bytes.
func (t *tuiState) appendConsoleBytes(b []byte) {
	t.mu.Lock()
	t.consolePartial = append(t.consolePartial, b...)
	var done []string
	for {
		i := -1
		for k, c := range t.consolePartial {
			if c == '\n' {
				i = k
				break
			}
		}
		if i < 0 {
			break
		}
		line := string(t.consolePartial[:i])
		t.consolePartial = t.consolePartial[i+1:]
		line = strings.TrimRight(line, "\r")
		done = append(done, line)
		t.console = append(t.console, line)
	}
	if len(t.console) > tuiConsoleMaxLines {
		t.console = append([]string(nil), t.console[len(t.console)-tuiConsoleMaxLines:]...)
	}
	t.mu.Unlock()
	if len(done) > 0 {
		t.notifyRender()
	}
}

func (t *tuiState) appendConsole(text string) {
	t.appendConsoleBytes([]byte(text))
}

func (t *tuiState) setFocus(gen uint64) {
	t.mu.Lock()
	t.focusGen = gen
	t.mu.Unlock()
	t.notifyRender()
}

func (t *tuiState) focus() uint64 {
	t.mu.Lock()
	f := t.focusGen
	t.mu.Unlock()
	return f
}

func (t *tuiState) cycleFocus() {
	order := t.m.orderSnapshot()
	cur := t.focus()
	next := uint64(0)
	if cur == 0 {
		if len(order) > 0 {
			next = order[0]
		}
	} else {
		for i, id := range order {
			if id == cur {
				if i+1 < len(order) {
					next = order[i+1]
				}
				break
			}
		}
	}
	t.setFocus(next)
}

func (t *tuiState) requestQuit() {
	t.stopOnce.Do(func() { close(t.stopCh) })
}

func (t *tuiState) stopped() bool {
	select {
	case <-t.stopCh:
		return true
	default:
		return false
	}
}

func (t *tuiState) start() {
	t.renderDone = make(chan struct{})
	go t.inputLoop()
	go t.renderLoop()
}

func (t *tuiState) stop() {
	t.requestQuit()
	if t.renderDone != nil {
		<-t.renderDone
	}
}

func (t *tuiState) inputLoop() {
	buf := make([]byte, 64)
	for {
		if t.stopped() {
			return
		}
		n, err := t.term.ReadInput(buf)
		if err != nil {
			t.requestQuit()
			return
		}
		for _, b := range buf[:n] {
			if t.stopped() {
				return
			}
			t.handleByte(b)
		}
	}
}

func (t *tuiState) renderLoop() {
	defer close(t.renderDone)
	tk := time.NewTicker(100 * time.Millisecond)
	defer tk.Stop()
	for {
		t.Render()
		select {
		case <-t.stopCh:
			return
		case <-t.notify:
		case <-tk.C:
		}
	}
}

// handleByte processes one raw keyboard byte: Ctrl+] switches focus, bytes in
// the console pane edit/run the management command line, bytes in a module
// pane go to that module's stdin (Ctrl+D there closes its stdin).
func (t *tuiState) handleByte(b byte) {
	if t.escState != 0 {
		// Swallow an escape sequence in the console so arrow keys etc. do not
		// insert garbage into the command line.
		switch t.escState {
		case 1:
			if b == '[' || b == 'O' {
				t.escState = 2
			} else {
				t.escState = 0
			}
		case 2:
			if b >= 0x40 && b <= 0x7e {
				t.escState = 0
			}
		}
		return
	}
	if b == 0x1d { // Ctrl+]
		t.cycleFocus()
		return
	}
	focus := t.focus()
	if focus == 0 {
		switch b {
		case 0x1b:
			t.escState = 1
		case '\r', '\n':
			t.mu.Lock()
			line := strings.TrimSpace(string(t.input))
			t.input = nil
			t.mu.Unlock()
			if line != "" {
				select {
				case t.cmdCh <- line:
				default:
				}
			}
			t.notifyRender()
		case 0x7f, 0x08:
			t.mu.Lock()
			if n := len(t.input); n > 0 {
				t.input = t.input[:n-1]
			}
			t.mu.Unlock()
			t.notifyRender()
		case 0x03:
			t.mu.Lock()
			t.input = nil
			t.mu.Unlock()
			t.notifyRender()
		case 0x04:
			t.mu.Lock()
			empty := len(t.input) == 0
			t.mu.Unlock()
			if empty {
				t.requestQuit()
			}
		default:
			if b >= 0x20 && b != 0x7f {
				t.mu.Lock()
				t.input = append(t.input, b)
				t.mu.Unlock()
				t.notifyRender()
			}
		}
		return
	}
	// module pane focused: behave like a normal cooked terminal line
	// discipline for Enter (a keyboard Enter arrives as CR in raw mode; a
	// module reading lines with bufio.Scanner/ReadString expects LF).
	if b == '\r' {
		b = '\n'
	}
	if b == 0x04 { // Ctrl+D closes that module's stdin
		if vt := t.m.vtOf(focus); vt != nil {
			vt.CloseInput()
		}
		t.notifyRender()
		return
	}
	if vt := t.m.vtOf(focus); vt != nil {
		vt.Feed([]byte{b})
	}
}

// sanitizeLine makes arbitrary module output safe to place in one screen row:
// control characters are dropped and escape sequences are stripped.
func sanitizeLine(s string) string {
	var b strings.Builder
	esc := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if esc != 0 {
			switch esc {
			case 1:
				if c == '[' || c == 'O' {
					esc = 2
				} else {
					esc = 0
				}
			case 2:
				if c >= 0x40 && c <= 0x7e {
					esc = 0
				}
			}
			continue
		}
		switch {
		case c == 0x1b:
			esc = 1
		case c == '\t':
			b.WriteByte(' ')
		case c < 0x20 || c == 0x7f:
			// drop other control characters
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func fitLine(s string, width int) string {
	s = sanitizeLine(s)
	r := []rune(s)
	if len(r) > width {
		r = r[:width]
	}
	return string(r) + strings.Repeat(" ", width-len(r))
}

func (t *tuiState) genStateLabel(cg *ctlGen) string {
	m := t.m
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case cg.unmapped:
		return "unmapped"
	case cg.running != nil:
		return "running"
	case cg.last == nil:
		return "idle"
	case cg.last.err != nil:
		return "error"
	default:
		return fmt.Sprintf("exited=%d", cg.last.result)
	}
}

// Render builds and writes one full screen frame. It is safe to call directly
// from tests (with a fake Terminal).
func (t *tuiState) Render() {
	cols, rows := t.term.Size()
	if cols < 40 {
		cols = 40
	}
	if rows < 10 {
		rows = 10
	}
	width := cols - 1

	t.mu.Lock()
	clines := append([]string(nil), t.console...)
	cpartial := string(t.consolePartial)
	input := string(t.input)
	focus := t.focusGen
	t.mu.Unlock()

	frame := make([]string, 0, rows)
	focusName := "console"
	if focus != 0 {
		focusName = fmt.Sprintf("gen %d", focus)
	}
	status := fmt.Sprintf(" Vino | focus: %s | Ctrl+] next pane | Ctrl+D on empty line exits | panes have independent stdin/stdout/stderr", focusName)
	frame = append(frame, fitLine(status, width))

	consoleH := rows / 3
	if consoleH < 4 {
		consoleH = 4
	}
	if consoleH > rows-4 {
		consoleH = rows - 4
	}
	// management console pane
	chead := "── console"
	if focus == 0 {
		chead = "── ▶ console"
	}
	frame = append(frame, fitLine(chead+" "+strings.Repeat("─", 8)+" management commands & results "+strings.Repeat("─", 8), width))
	contentRows := consoleH - 1
	disp := append([]string(nil), clines...)
	if cpartial != "" {
		disp = append(disp, cpartial)
	}
	if focus == 0 {
		// bottom row is the editable command line
		contentRows--
		if contentRows < 0 {
			contentRows = 0
		}
	}
	start := len(disp) - contentRows
	if start < 0 {
		start = 0
	}
	shown := 0
	for _, l := range disp[start:] {
		frame = append(frame, fitLine(l, width))
		shown++
	}
	for ; shown < contentRows; shown++ {
		frame = append(frame, fitLine("", width))
	}
	if focus == 0 {
		frame = append(frame, fitLine("myos> "+input+"_", width))
	}

	// module panes: one pane per generation; each pane shows only that
	// generation's own virtual terminal output.
	order := t.m.orderSnapshot()
	var mods []*ctlGen
	for _, id := range order {
		if cg, err := t.m.gen(id); err == nil {
			mods = append(mods, cg)
		}
	}
	rem := rows - len(frame)
	if len(mods) > 0 && rem >= 3 {
		paneH := rem / len(mods)
		if paneH < 3 {
			paneH = 3
		}
		maxPanes := rem / paneH
		if maxPanes > len(mods) {
			maxPanes = len(mods)
		}
		if maxPanes < 1 {
			maxPanes = 1
		}
		for i := 0; i < maxPanes; i++ {
			cg := mods[i]
			head := fmt.Sprintf("── gen %d %s [%s]", cg.id, cg.entryName, t.genStateLabel(cg))
			if focus == cg.id {
				head = fmt.Sprintf("── ▶ gen %d %s [%s] (keys go to this module's stdin)", cg.id, cg.entryName, t.genStateLabel(cg))
			}
			frame = append(frame, fitLine(head+" "+strings.Repeat("─", 8), width))
			var vlines []string
			vpartial := ""
			if cg.vt != nil {
				vlines, vpartial = cg.vt.Snapshot()
			}
			vdisp := append([]string(nil), vlines...)
			if vpartial != "" {
				vdisp = append(vdisp, vpartial)
			}
			h := paneH - 1
			s := len(vdisp) - h
			if s < 0 {
				s = 0
			}
			content := vdisp[s:]
			for k := 0; k < h; k++ {
				if k < len(content) {
					frame = append(frame, fitLine(content[k], width))
				} else {
					frame = append(frame, fitLine("", width))
				}
			}
		}
		if hidden := len(mods) - maxPanes; hidden > 0 {
			frame = append(frame, fitLine(fmt.Sprintf("── (%d more module(s) hidden; Ctrl+] cycles focus, or `focus <gen>`)", hidden), width))
		}
	} else if len(mods) == 0 {
		frame = append(frame, fitLine("── no module loaded: `load <image.myx>` then `start` (or pass image paths on the command line)", width))
	}
	for len(frame) < rows {
		frame = append(frame, fitLine("", width))
	}
	if len(frame) > rows {
		frame = frame[:rows]
	}

	var b strings.Builder
	b.WriteString("\x1b[H")
	for i, l := range frame {
		b.WriteString(l)
		b.WriteString("\x1b[K")
		if i != len(frame)-1 {
			b.WriteString("\r\n")
		}
	}
	_, _ = t.term.Write([]byte(b.String()))
}

// runInteractive runs the full-screen console on term until the user exits
// (Ctrl+D on an empty command line, or `quit`/`exit`). The host exits only
// because it decided to; modules that are still running are simply ended with
// the process.
func (m *Manager) runInteractive(term Terminal, loadInitial func() error) error {
	t := newTUI(m, term)
	m.setTUI(t)
	if err := term.EnterRaw(); err != nil {
		m.setTUI(nil)
		m.out("full-screen console unavailable (%v); falling back to line mode\n", err)
		if lerr := loadInitial(); lerr != nil {
			return lerr
		}
		return m.runScript(os.Stdin, true)
	}
	defer func() {
		t.stop()
		term.LeaveRaw()
		m.setTUI(nil)
	}()
	t.start()
	if err := loadInitial(); err != nil {
		return err
	}
	t.notifyRender()
	for {
		select {
		case <-t.stopCh:
			return nil
		case line := <-t.cmdCh:
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			err := m.exec(line)
			if err == errCtlQuit {
				t.requestQuit()
				continue
			}
			if err != nil {
				m.out("error: %v\n", err)
			}
		}
	}
}
