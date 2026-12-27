// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package myoscore

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// ---------------------------------------------------------------------------
// Full-screen console (TUI)
//
// One terminal shows a management console and one pane per module generation,
// with the visual language of modern TUIs (inspired by witr / lazygit / k9s):
// a brand header, a clickable tab strip, rounded colored panels, state badges,
// a contextual hint bar, and real mouse support (click a pane or tab to focus
// it, wheel to scroll). Keyboard input always goes to the focused pane:
//
//   - console pane: edit/run management commands (history with arrows, cursor
//     editing, Enter runs, Ctrl+C clears, Ctrl+D on an empty line exits);
//   - module pane: keys go only to that module's own stdin (Enter sends a
//     newline, Ctrl+D closes its stdin); the module's output only appears in
//     its own pane.
//
// Focus switching: click a pane or tab, or use Tab / Shift+Tab (Ctrl+] is kept
// as a keyboard-only cycle). Scrolling: mouse wheel or PageUp/PageDown over the
// focused pane.
// ---------------------------------------------------------------------------

// rect is a panel rectangle in 0-based cells; x0..x1 and y0..y1 are inclusive.
type rect struct{ x0, y0, x1, y1 int }

func (r rect) w() int { return r.x1 - r.x0 + 1 }
func (r rect) h() int { return r.y1 - r.y0 + 1 }
func (r rect) contains(x, y int) bool {
	return x >= r.x0 && x <= r.x1 && y >= r.y0 && y <= r.y1
}

type paneGeom struct {
	gen uint64
	r   rect
}

type tabHit struct {
	gen uint64
	x0  int
	x1  int
}

// layout is the panel geometry of the last rendered frame; mouse events are
// hit-tested against it.
type layout struct {
	cols, rows     int
	tabY, footerY  int
	console        rect
	consoleLogRows int
	modules        []paneGeom
	tabHits        []tabHit
}

// seg is one styled text run inside a pane line.
type seg struct {
	sgr  string
	text string
}

// paneLine is one content row of a pane, made of styled segments.
type paneLine []seg

func (l paneLine) plain() string {
	var b strings.Builder
	for _, s := range l {
		b.WriteString(s.text)
	}
	return b.String()
}

func (l paneLine) width() int { return textWidth(l.plain()) }

// tuiState is the full-screen console multiplexer.
type tuiState struct {
	m    *Manager
	term Terminal

	mu             sync.Mutex
	console        []string // completed management-console lines
	consolePartial []byte
	consoleScroll  int // lines scrolled up from the tail (0 = follow)
	input          []rune
	cursor         int
	history        []string
	histIdx        int
	focusGen       uint64 // 0 = management console, otherwise a generation id
	moduleScroll   map[uint64]int
	flash          string
	flashUntil     time.Time
	lastLayout     layout
	lastCols       int
	lastRows       int

	cmdCh      chan string
	stopCh     chan struct{}
	stopOnce   sync.Once
	notify     chan struct{}
	renderDone chan struct{}
}

const tuiConsoleMaxLines = 4000

func newTUI(m *Manager, term Terminal) *tuiState {
	return &tuiState{
		m:            m,
		term:         term,
		moduleScroll: map[uint64]int{},
		cmdCh:        make(chan string, 16),
		stopCh:       make(chan struct{}),
		notify:       make(chan struct{}, 1),
	}
}

func (t *tuiState) notifyRender() {
	select {
	case t.notify <- struct{}{}:
	default:
	}
}

// appendConsoleBytes appends host/console output bytes to the console log.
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
	for _, line := range done {
		if strings.HasPrefix(line, "error:") {
			t.flash = line
			t.flashUntil = time.Now().Add(8 * time.Second)
		}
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

// cycleFocus moves the focus by step positions across
// console, gen1, gen2, ... (wrapping).
func (t *tuiState) cycleFocus(step int) {
	order := t.m.orderSnapshot()
	cur := t.focus()
	idx := 0
	for i, id := range order {
		if id == cur {
			idx = i + 1
			break
		}
	}
	pos := idx + step
	if pos < 0 {
		pos += len(order) + 1
	}
	pos %= len(order) + 1
	var next uint64
	if pos > 0 {
		next = order[pos-1]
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
	var evs [32]Event
	for {
		if t.stopped() {
			return
		}
		n, err := t.term.ReadEvents(evs[:])
		if err != nil {
			t.requestQuit()
			return
		}
		for i := 0; i < n; i++ {
			if t.stopped() {
				return
			}
			t.handleEvent(evs[i])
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

// ---------------------------------------------------------------------------
// Event handling
// ---------------------------------------------------------------------------

func (t *tuiState) handleEvent(ev Event) {
	switch ev.Kind {
	case EvResize:
		t.notifyRender()
	case EvMouse:
		t.handleMouse(ev.Mouse)
	case EvKey:
		t.handleKey(ev.Key)
	}
}

func (t *tuiState) handleMouse(me MouseEvent) {
	switch me.Action {
	case MousePress:
		if me.Button != 0 {
			return
		}
		if gen, ok := t.paneAt(me.X, me.Y); ok {
			t.setFocus(gen)
		}
	case MouseWheelUp:
		t.scrollAt(me.X, me.Y, 3) // scroll back (towards earlier lines)
	case MouseWheelDown:
		t.scrollAt(me.X, me.Y, -3)
	}
}

// paneAt maps a cell to a pane: a tab hit, the console pane or a module pane.
func (t *tuiState) paneAt(x, y int) (uint64, bool) {
	t.mu.Lock()
	l := t.lastLayout
	t.mu.Unlock()
	if x < 0 || y < 0 || x >= l.cols || y >= l.rows {
		return 0, false
	}
	if y == l.tabY {
		for _, th := range l.tabHits {
			if x >= th.x0 && x <= th.x1 {
				return th.gen, true
			}
		}
		return 0, false
	}
	if l.console.contains(x, y) {
		return 0, true
	}
	for _, mg := range l.modules {
		if mg.r.contains(x, y) {
			return mg.gen, true
		}
	}
	return 0, false
}

// moduleRect returns the rect of a visible module pane.
func (t *tuiState) moduleRect(gen uint64) (rect, bool) {
	t.mu.Lock()
	l := t.lastLayout
	t.mu.Unlock()
	for _, mg := range l.modules {
		if mg.gen == gen {
			return mg.r, true
		}
	}
	return rect{}, false
}

// scrollAt scrolls the pane under (x, y) by delta lines (positive scrolls back
// towards earlier output, negative scrolls towards the tail).
func (t *tuiState) scrollAt(x, y, delta int) {
	t.mu.Lock()
	l := t.lastLayout
	t.mu.Unlock()
	if l.console.contains(x, y) {
		t.scrollPane(0, delta)
		return
	}
	for _, mg := range l.modules {
		if mg.r.contains(x, y) {
			t.scrollPane(mg.gen, delta)
			return
		}
	}
}

// scrollPane adjusts the scroll offset of a pane (gen 0 = console); the offset
// counts lines hidden below the pane (0 follows the tail).
func (t *tuiState) scrollPane(gen uint64, delta int) {
	if gen == 0 {
		t.mu.Lock()
		l := t.lastLayout
		t.mu.Unlock()
		rows := l.consoleLogRows
		if rows < 1 {
			rows = 1
		}
		maxScroll := t.consoleLineCount() - rows
		if maxScroll < 0 {
			maxScroll = 0
		}
		t.mu.Lock()
		t.consoleScroll += delta
		if t.consoleScroll > maxScroll {
			t.consoleScroll = maxScroll
		}
		if t.consoleScroll < 0 {
			t.consoleScroll = 0
		}
		t.mu.Unlock()
		t.notifyRender()
		return
	}
	cg, err := t.m.gen(gen)
	if err != nil || cg.vt == nil {
		return
	}
	rows := 8
	if r, ok := t.moduleRect(gen); ok {
		rows = r.h() - 2
	}
	if rows < 1 {
		rows = 1
	}
	lines, partial := cg.vt.Snapshot()
	total := len(lines)
	if partial != "" {
		total++
	}
	maxScroll := total - rows
	if maxScroll < 0 {
		maxScroll = 0
	}
	t.mu.Lock()
	off := t.moduleScroll[gen] + delta
	if off > maxScroll {
		off = maxScroll
	}
	if off < 0 {
		off = 0
	}
	t.moduleScroll[gen] = off
	t.mu.Unlock()
	t.notifyRender()
}

func (t *tuiState) consoleLineCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := len(t.console)
	if len(t.consolePartial) > 0 {
		n++
	}
	return n
}

func (t *tuiState) handleKey(k []byte) {
	s := string(k)
	focus := t.focus()
	// Pane-independent focus switching.
	switch s {
	case keyTab, "\x1d":
		t.cycleFocus(1)
		return
	case keyShiftTab:
		t.cycleFocus(-1)
		return
	}
	// Page scrolling of the focused pane.
	if s == keyPgUp || s == keyPgDn {
		rows := 8
		if focus == 0 {
			t.mu.Lock()
			rows = t.lastLayout.consoleLogRows
			t.mu.Unlock()
		} else if r, ok := t.moduleRect(focus); ok {
			rows = r.h() - 2
		}
		if rows < 2 {
			rows = 2
		}
		delta := -(rows - 1)
		if s == keyPgUp {
			delta = rows - 1
		}
		t.scrollPane(focus, delta)
		return
	}
	if focus == 0 {
		t.handleConsoleKey(s)
		return
	}
	t.handleModuleKey(focus, s)
}

func (t *tuiState) handleConsoleKey(s string) {
	switch s {
	case keyEnter:
		t.submit()
	case keyBack, "\b":
		t.mu.Lock()
		if t.cursor > 0 {
			t.input = append(t.input[:t.cursor-1], t.input[t.cursor:]...)
			t.cursor--
		}
		t.mu.Unlock()
		t.notifyRender()
	case keyDelete:
		t.mu.Lock()
		if t.cursor < len(t.input) {
			t.input = append(t.input[:t.cursor], t.input[t.cursor+1:]...)
		}
		t.mu.Unlock()
		t.notifyRender()
	case keyLeft:
		t.mu.Lock()
		if t.cursor > 0 {
			t.cursor--
		}
		t.mu.Unlock()
		t.notifyRender()
	case keyRight:
		t.mu.Lock()
		if t.cursor < len(t.input) {
			t.cursor++
		}
		t.mu.Unlock()
		t.notifyRender()
	case keyHome, "\x1b[1~", "\x1bOH":
		t.mu.Lock()
		t.cursor = 0
		t.mu.Unlock()
		t.notifyRender()
	case keyEnd, "\x1b[4~", "\x1bOF":
		t.mu.Lock()
		t.cursor = len(t.input)
		t.mu.Unlock()
		t.notifyRender()
	case keyUp:
		t.historyMove(-1)
	case keyDown:
		t.historyMove(1)
	case "\x03": // Ctrl+C: clear the current line
		t.mu.Lock()
		t.input = nil
		t.cursor = 0
		t.mu.Unlock()
		t.notifyRender()
	case "\x04": // Ctrl+D on an empty line exits
		t.mu.Lock()
		empty := len(t.input) == 0
		t.mu.Unlock()
		if empty {
			t.requestQuit()
		}
	case "\x0c": // Ctrl+L: clear console log
		t.mu.Lock()
		t.console = nil
		t.consolePartial = nil
		t.consoleScroll = 0
		t.mu.Unlock()
		t.notifyRender()
	default:
		r, size := utf8.DecodeRuneInString(s)
		if size == len(s) && r >= 0x20 && r != 0x7f {
			t.mu.Lock()
			if len(t.input) < 2048 {
				t.input = append(t.input, 0)
				copy(t.input[t.cursor+1:], t.input[t.cursor:])
				t.input[t.cursor] = r
				t.cursor++
			}
			t.mu.Unlock()
			t.notifyRender()
		}
	}
}

func (t *tuiState) historyMove(dir int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.history) == 0 {
		return
	}
	idx := t.histIdx + dir
	if idx < 0 {
		idx = 0
	}
	if idx > len(t.history) {
		idx = len(t.history)
	}
	t.histIdx = idx
	if idx == len(t.history) {
		t.input = nil
		t.cursor = 0
	} else {
		t.input = []rune(t.history[idx])
		t.cursor = len(t.input)
	}
	t.notifyRender()
}

func (t *tuiState) submit() {
	t.mu.Lock()
	in := strings.TrimSpace(string(t.input))
	if in == "" {
		t.mu.Unlock()
		return
	}
	t.history = append(t.history, in)
	if len(t.history) > 200 {
		t.history = t.history[len(t.history)-200:]
	}
	t.histIdx = len(t.history)
	t.input = nil
	t.cursor = 0
	t.flash = ""
	t.mu.Unlock()
	// Echo the command into the console log (styled via the "❯ " prefix).
	t.appendConsoleBytes([]byte("❯ " + in + "\n"))
	select {
	case t.cmdCh <- in:
	default:
		t.setFlash("console is busy: command queue full")
	}
	t.notifyRender()
}

func (t *tuiState) setFlash(msg string) {
	t.mu.Lock()
	t.flash = msg
	t.flashUntil = time.Now().Add(6 * time.Second)
	t.mu.Unlock()
	t.notifyRender()
}

func (t *tuiState) handleModuleKey(gen uint64, s string) {
	vt := t.m.vtOf(gen)
	if vt == nil {
		return
	}
	if s == "\x04" { // Ctrl+D closes the module's stdin (EOF)
		vt.CloseInput()
		t.notifyRender()
		return
	}
	// Behave like a cooked terminal line discipline for Enter: a keyboard
	// Enter arrives as CR; a module reading lines expects LF.
	if s == keyEnter {
		s = "\n"
	}
	vt.Feed([]byte(s))
}

// ---------------------------------------------------------------------------
// Rendering helpers
// ---------------------------------------------------------------------------

// moduleState returns the glyph, label and color of a generation's run state.
func (t *tuiState) moduleState(cg *ctlGen) (glyph, label string, color int) {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	switch {
	case cg.unmapped:
		return "◌", "unmapped", pMuted
	case cg.running != nil:
		return "◉", "running", pGreen
	case cg.last == nil:
		return "◦", "idle", pMuted
	case cg.last.err != nil:
		return "✖", "error", pRed
	default:
		return "✔", fmt.Sprintf("exited %d", cg.last.result), pAmber
	}
}

// shortEntry turns a module entry name like "myos/mod98.Run" into "mod98".
func shortEntry(entry string) string {
	s := strings.TrimPrefix(entry, "myos/")
	s = strings.TrimSuffix(s, ".Run")
	return s
}

// consoleLineStyle picks the color of a management-console line.
func consoleLineStyle(line string) string {
	switch {
	case strings.HasPrefix(line, "error:"):
		return style(pRed, -1, "b")
	case strings.HasPrefix(line, "❯"):
		return style(pPurple, -1, "b")
	case strings.Contains(line, "finished with error"), strings.Contains(line, "module panic"),
		strings.Contains(line, "requested exit"):
		return style(pRed, -1)
	case strings.HasPrefix(line, "gen ") && strings.Contains(line, " loaded"):
		return style(pCyan, -1)
	case strings.HasPrefix(line, "started gen "):
		return style(pGreen, -1)
	case strings.HasPrefix(line, "gen ") && strings.Contains(line, " finished"):
		return style(pAmber, -1)
	case strings.HasPrefix(line, "run gen "), strings.HasPrefix(line, "wait gen "),
		strings.HasPrefix(line, "call gen "), strings.HasPrefix(line, "run route "):
		return style(pCyan, -1)
	case strings.HasPrefix(line, "focus ->"):
		return style(pPurple, -1)
	case strings.HasPrefix(line, "input gen "), strings.HasPrefix(line, "eof gen "):
		return style(pPurple, -1)
	default:
		return style(pText, -1)
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// truncateSegs truncates a styled line to at most width cells and pads it to
// exactly width cells.
func truncateSegs(segs paneLine, width int) paneLine {
	if width <= 0 {
		return nil
	}
	out := make(paneLine, 0, len(segs)+1)
	left := width
	for _, s := range segs {
		if left <= 0 {
			break
		}
		w := textWidth(s.text)
		if w <= left {
			out = append(out, s)
			left -= w
			continue
		}
		out = append(out, seg{s.sgr, truncateWidth(s.text, left)})
		left = 0
	}
	if left > 0 {
		out = append(out, seg{"", strings.Repeat(" ", left)})
	}
	return out
}

// drawPane renders a bordered panel of exactly w x h cells with a styled
// title embedded in the top border and pre-styled content rows.
func drawPane(w, h int, focused bool, title paneLine, lines []paneLine) []string {
	if w < 6 || h < 3 {
		out := make([]string, 0, maxInt(h, 0))
		for i := 0; i < h; i++ {
			out = append(out, strings.Repeat(" ", maxInt(w, 0)))
		}
		return out
	}
	bOrder := style(pDim, -1)
	if focused {
		bOrder = style(pAccent, -1, "b")
	}
	innerW := w - 2
	innerH := h - 2
	out := make([]string, 0, h)

	// top border: ╭─ title ─────╮
	tr := &tuiRow{}
	tr.add(bOrder, "╭─ ")
	room := w - 4
	tw := title.width()
	if tw > room {
		title = truncateSegs(title, room)
		tw = title.width()
	}
	if tw == 0 {
		// no title: just a full rule
		tr = &tuiRow{}
		tr.add(bOrder, "╭"+strings.Repeat("─", w-2)+"╮")
		out = append(out, tr.String())
	} else {
		for _, s := range title {
			tr.add(s.sgr, s.text)
		}
		tr.add(bOrder, " ")
		fillN := w - 5 - tw
		if fillN > 0 {
			tr.add(bOrder, strings.Repeat("─", fillN))
		}
		tr.add(bOrder, "╮")
		out = append(out, tr.String())
	}

	// content rows
	for i := 0; i < innerH; i++ {
		row := &tuiRow{}
		row.add(bOrder, "│")
		var line paneLine
		if i < len(lines) {
			line = truncateSegs(lines[i], innerW)
		} else {
			line = paneLine{{"", strings.Repeat(" ", innerW)}}
		}
		for _, s := range line {
			row.add(s.sgr, s.text)
		}
		row.add(bOrder, "│")
		out = append(out, row.String())
	}

	// bottom border: ╰────────╯
	br := &tuiRow{}
	br.add(bOrder, "╰"+strings.Repeat("─", w-2)+"╯")
	out = append(out, br.String())
	return out
}

// consoleSnapshot returns a snapshot of the console log lines (including a
// pending partial line) and the input line state.
func (t *tuiState) consoleSnapshot() (lines []string, scroll int, input []rune, cursor int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines = append(lines, t.console...)
	if len(t.consolePartial) > 0 {
		lines = append(lines, string(t.consolePartial))
	}
	return lines, t.consoleScroll, append([]rune(nil), t.input...), t.cursor
}

// moduleSnapshot returns the module's output lines (including pending partial).
func moduleSnapshot(cg *ctlGen) []string {
	if cg.vt == nil {
		return nil
	}
	lines, partial := cg.vt.Snapshot()
	if partial != "" {
		lines = append(lines, partial)
	}
	return lines
}

// renderConsolePane renders the management console pane and records its log
// row count in lop.
func (t *tuiState) renderConsolePane(r rect, focus uint64, lop *layout) []string {
	logRows := r.h() - 3 // inner rows minus the input row
	if logRows < 1 {
		logRows = 1
	}
	lop.consoleLogRows = logRows
	lines, scroll, input, cursor := t.consoleSnapshot()
	maxScroll := len(lines) - logRows
	if maxScroll < 0 {
		maxScroll = 0
	}
	if scroll > maxScroll {
		scroll = maxScroll
		t.mu.Lock()
		t.consoleScroll = scroll
		t.mu.Unlock()
	}
	if scroll < 0 {
		scroll = 0
	}
	end := len(lines) - scroll
	if end < 0 {
		end = 0
	}
	start := end - logRows
	if start < 0 {
		start = 0
	}
	content := make([]paneLine, 0, logRows+1)
	for _, line := range lines[start:end] {
		content = append(content, paneLine{{consoleLineStyle(line), sanitizeLine(line)}})
	}
	for len(content) < logRows {
		content = append(content, paneLine{})
	}
	// input row (always the last inner row)
	inLine := paneLine{}
	if focus == 0 {
		inLine = append(inLine, seg{style(pAccent, -1, "b"), "❯ "})
		for i, rn := range input {
			if i == cursor {
				inLine = append(inLine, seg{style(pWhite, pAccent, "b"), string(rn)})
			} else {
				inLine = append(inLine, seg{style(pText, -1), string(rn)})
			}
		}
		if cursor >= len(input) {
			inLine = append(inLine, seg{style(pAccent, -1, "b"), "▌"})
		}
	} else {
		inLine = append(inLine, seg{style(pDim, -1), "❯ "})
		inLine = append(inLine, seg{style(pMuted, -1), string(input)})
		if len(input) == 0 {
			inLine = append(inLine, seg{style(pDim, -1), "click here to type commands"})
		}
	}
	content = append(content, inLine)

	title := paneLine{
		{style(pAccent, -1, "b"), "❯ "},
		{style(pWhite, -1, "b"), "console"},
		{style(pMuted, -1), " • management"},
	}
	if focus == 0 {
		title = append(title, seg{style(pGreen, -1, "b"), " • typing"})
	}
	if scroll > 0 {
		title = append(title, seg{style(pAmber, -1, "b"), fmt.Sprintf(" • ▴ %d", scroll)})
	}
	return drawPane(r.w(), r.h(), focus == 0, title, content)
}

// renderModulePane renders one module's pane: its own virtual terminal output
// only, with its own scroll offset.
func (t *tuiState) renderModulePane(cg *ctlGen, r rect, focus uint64) []string {
	lines := moduleSnapshot(cg)
	rows := r.h() - 2
	if rows < 1 {
		rows = 1
	}
	t.mu.Lock()
	scroll := t.moduleScroll[cg.id]
	t.mu.Unlock()
	maxScroll := len(lines) - rows
	if maxScroll < 0 {
		maxScroll = 0
	}
	if scroll > maxScroll {
		scroll = maxScroll
		t.mu.Lock()
		t.moduleScroll[cg.id] = scroll
		t.mu.Unlock()
	}
	if scroll < 0 {
		scroll = 0
	}
	end := len(lines) - scroll
	if end < 0 {
		end = 0
	}
	start := end - rows
	if start < 0 {
		start = 0
	}
	content := make([]paneLine, 0, rows)
	for _, line := range lines[start:end] {
		content = append(content, paneLine{{style(pText, -1), sanitizeLine(line)}})
	}
	if len(content) == 0 {
		glyph, label, _ := t.moduleState(cg)
		hint := fmt.Sprintf("(%s - no output yet)", label)
		if glyph == "◦" || glyph == "◌" {
			hint = "(no output)"
		} else if glyph == "✔" || glyph == "✖" {
			hint = fmt.Sprintf("(%s, no output)", label)
		}
		content = append(content, paneLine{{style(pDim, -1), hint}})
	}
	for len(content) < rows {
		content = append(content, paneLine{})
	}

	glyph, label, gcol := t.moduleState(cg)
	title := paneLine{
		{style(gcol, -1, "b"), glyph + " "},
		{style(pWhite, -1, "b"), fmt.Sprintf("gen %d", cg.id)},
		{style(pMuted, -1), " • "},
		{style(pCyan, -1, "b"), shortEntry(cg.entryName)},
		{style(pMuted, -1), " • "},
		{style(gcol, -1), label},
	}
	if focus == cg.id {
		title = append(title, seg{style(pGreen, -1, "b"), " • ▸ typing"})
	}
	if scroll > 0 {
		title = append(title, seg{style(pAmber, -1, "b"), fmt.Sprintf(" • ▴ %d", scroll)})
	}
	return drawPane(r.w(), r.h(), focus == cg.id, title, content)
}

var welcomeLogo = []string{
	"██╗   ██╗██╗███╗   ██╗ ██████╗ ",
	"██║   ██║██║████╗  ██║██╔═══██╗",
	"██║   ██║██║██╔██╗ ██║██║   ██║",
	"╚██╗ ██╔╝██║██║╚██╗██║██║   ██║",
	" ╚████╔╝ ██║██║ ╚████║╚██████╔╝",
	"  ╚═══╝  ╚═╝╚═╝  ╚═══╝ ╚═════╝ ",
}

var welcomeLogoColors = []int{117, 117, 111, 111, 141, 141}

// renderWelcome renders the empty-state card: brand logo, tagline and quick
// start hints, centered inside a bordered panel.
func (t *tuiState) renderWelcome(r rect, focus uint64) []string {
	innerW := r.w() - 2
	innerH := r.h() - 2
	type lrow struct {
		segs   paneLine
		center bool
	}
	plainRow := func(s, sgr string) lrow {
		return lrow{segs: paneLine{{sgr, s}}}
	}
	hint := func(parts ...seg) lrow { return lrow{segs: paneLine(parts)} }
	accent := func(s string) seg { return seg{style(pAccent, -1, "b"), s} }
	muted := func(s string) seg { return seg{style(pMuted, -1), s} }
	full := func(withLogo bool) []lrow {
		var out []lrow
		if withLogo {
			for i, l := range welcomeLogo {
				out = append(out, lrow{segs: paneLine{{style(welcomeLogoColors[i], -1, "b"), l}}, center: true})
			}
			out = append(out, lrow{})
		}
		out = append(out, lrow{segs: paneLine{{style(pWhite, -1, "b"), "Vino is not an OS!"}}, center: true})
		out = append(out, lrow{segs: paneLine{{style(pMuted, -1), "native module host • one Go runtime • native machine-code modules"}}, center: true})
		out = append(out, lrow{})
		out = append(out, plainRow("QUICK START", style(pPurple, -1, "b")))
		out = append(out, lrow{})
		out = append(out, hint(accent("  load "), muted("research/proto/build/mod98-meta.myx"), muted("   load a module image")))
		out = append(out, hint(accent("  start 1"), muted("   run it in its own goroutine")))
		out = append(out, hint(accent("  click a pane"), muted("   type straight into that module's stdin")))
		out = append(out, hint(accent("  Tab / click tab"), muted("   switch panels   •   "), accent("wheel"), muted("   scroll")))
		out = append(out, hint(accent("  Ctrl+D"), muted("   exit on an empty command line")))
		return out
	}
	rows := full(true)
	if len(rows) > innerH {
		rows = full(false)
	}
	if len(rows) > innerH {
		rows = rows[:innerH]
	}
	// Center the hint block as a whole so its lines stay left-aligned.
	blockW := 0
	for _, lr := range rows {
		if !lr.center && lr.segs.width() > blockW {
			blockW = lr.segs.width()
		}
	}
	blockPad := 0
	if blockW < innerW {
		blockPad = (innerW - blockW) / 2
	}
	content := make([]paneLine, 0, innerH)
	for _, lr := range rows {
		pad := 0
		if lr.center {
			pad = (innerW - lr.segs.width()) / 2
		} else {
			pad = blockPad
		}
		if pad < 0 {
			pad = 0
		}
		line := paneLine{{"", strings.Repeat(" ", pad)}}
		line = append(line, lr.segs...)
		content = append(content, line)
	}
	title := paneLine{
		{style(pAccent, -1, "b"), "✦ "},
		{style(pWhite, -1, "b"), "welcome"},
		{style(pMuted, -1), " • no modules loaded"},
	}
	return drawPane(r.w(), r.h(), false, title, content)
}

// buildHeader renders the top brand/stats row.
func (t *tuiState) buildHeader(cols int, gens []*ctlGen, now time.Time) string {
	var nRun, nExit, nErr int
	for _, cg := range gens {
		_, _, gcol := t.moduleState(cg)
		switch gcol {
		case pGreen:
			nRun++
		case pAmber:
			nExit++
		case pRed:
			nErr++
		}
	}
	mkLeft := func(full bool) *tuiRow {
		r := &tuiRow{}
		r.add(style(pBrandFg, pBrandBg, "b"), " Vino ")
		if full {
			r.add(style(pText, -1, "b"), " native module host ")
			r.add(style(pMuted, -1), "• "+runtime.Version()+" • MyOS prototype ")
		} else {
			r.add(style(pMuted, -1), " native module host ")
		}
		return r
	}
	plural := func(n int, one, many string) string {
		if n == 1 {
			return one
		}
		return many
	}
	right := &tuiRow{}
	right.add(style(pCyan, -1, "b"), fmt.Sprintf("◉ %d ", len(gens)))
	right.add(style(pMuted, -1), plural(len(gens), "module  ", "modules  "))
	right.add(style(pGreen, -1, "b"), fmt.Sprintf("▸ %d ", nRun))
	right.add(style(pMuted, -1), "running  ")
	right.add(style(pAmber, -1, "b"), fmt.Sprintf("✔ %d ", nExit))
	right.add(style(pMuted, -1), "exited  ")
	right.add(style(pRed, -1, "b"), fmt.Sprintf("✖ %d ", nErr))
	right.add(style(pMuted, -1), "failed  ")
	right.add(style(pMuted, -1), now.Format("15:04:05")+" ")
	left := mkLeft(true)
	if left.width+right.width >= cols {
		left = mkLeft(false)
	}
	row := &tuiRow{}
	row.b.WriteString(left.String())
	row.width = left.width
	row.fill("", cols-left.width-right.width)
	row.b.WriteString(right.String())
	row.width += right.width
	row.padTo(cols)
	return row.String()
}

// buildTabs renders the clickable tab strip and returns its hit boxes.
func (t *tuiState) buildTabs(cols int, focus uint64, gens []*ctlGen) (string, []tabHit) {
	row := &tuiRow{}
	var hits []tabHit
	x := 0
	mkTab := func(text, glyph string, glyphColor int, active bool) (string, int) {
		w := textWidth(text) + textWidth(glyph) + 3
		var b strings.Builder
		if active {
			b.WriteString(style(pAccentFg, pAccentBg, "b"))
			b.WriteString(" " + text + " ")
			b.WriteString(colReset)
			b.WriteString(bg256(pAccentBg))
			b.WriteString(style(glyphColor, -1, "b"))
			b.WriteString(glyph)
			b.WriteString(colReset)
			b.WriteString(style(pAccentFg, pAccentBg, "b"))
			b.WriteString(" ")
			b.WriteString(colReset)
		} else {
			b.WriteString(style(pTabFg, pTabBg))
			b.WriteString(" " + text + " ")
			b.WriteString(colReset)
			b.WriteString(bg256(pTabBg))
			b.WriteString(style(glyphColor, -1, "b"))
			b.WriteString(glyph)
			b.WriteString(colReset)
			b.WriteString(style(pTabFg, pTabBg))
			b.WriteString(" ")
			b.WriteString(colReset)
		}
		return b.String(), w
	}
	// console tab
	if label, w := mkTab("0 console", "❯", pCyan, focus == 0); x+w <= cols-1 {
		row.add("", label)
		hits = append(hits, tabHit{gen: 0, x0: x, x1: x + w - 1})
		x += w
		row.add("", " ")
		x++
	}
	hidden := 0
	for _, cg := range gens {
		glyph, _, gcol := t.moduleState(cg)
		text := fmt.Sprintf("%d %s", cg.id, shortEntry(cg.entryName))
		if r := []rune(text); len(r) > 14 {
			text = string(r[:14])
		}
		label, w := mkTab(text, glyph, gcol, focus == cg.id)
		if x+w > cols-1 {
			hidden++
			continue
		}
		row.add("", label)
		hits = append(hits, tabHit{gen: cg.id, x0: x, x1: x + w - 1})
		x += w
		row.add("", " ")
		x++
	}
	if hidden > 0 {
		more := fmt.Sprintf("+%d", hidden)
		row.add(style(pMuted, -1), " "+more)
		x += textWidth(more) + 1
	}
	row.padTo(cols)
	return row.String(), hits
}

// buildFooter renders the contextual hint bar with the flash message or brand
// on the right.
func (t *tuiState) buildFooter(cols int, focus uint64, gens []*ctlGen, flash string) string {
	var left paneLine
	if focus == 0 {
		left = paneLine{
			{style(pAccent, -1, "b"), " Tab"}, {style(pMuted, -1), " switch pane  "},
			{style(pAccent, -1, "b"), "click"}, {style(pMuted, -1), " focus pane/tab  "},
			{style(pAccent, -1, "b"), "Up/Dn"}, {style(pMuted, -1), " history  "},
			{style(pAccent, -1, "b"), "Enter"}, {style(pMuted, -1), " run  "},
			{style(pAccent, -1, "b"), "Ctrl+C"}, {style(pMuted, -1), " clear  "},
			{style(pAccent, -1, "b"), "Ctrl+D"}, {style(pMuted, -1), " quit  "},
			{style(pAccent, -1, "b"), "wheel"}, {style(pMuted, -1), " scroll  "},
		}
	} else {
		name := ""
		for _, cg := range gens {
			if cg.id == focus {
				name = shortEntry(cg.entryName)
				break
			}
		}
		left = paneLine{
			{style(pGreen, -1, "b"), fmt.Sprintf(" typing ▸ gen %d (%s)", focus, name)},
			{style(pMuted, -1), "  "},
			{style(pAccent, -1, "b"), "Enter"}, {style(pMuted, -1), " newline  "},
			{style(pAccent, -1, "b"), "Ctrl+D"}, {style(pMuted, -1), " EOF  "},
			{style(pAccent, -1, "b"), "Tab"}, {style(pMuted, -1), " switch  "},
			{style(pAccent, -1, "b"), "wheel"}, {style(pMuted, -1), " scroll  "},
			{style(pAccent, -1, "b"), "click"}, {style(pMuted, -1), " switch  "},
		}
	}
	right := paneLine{{style(pBrandFg, pBrandBg, "b"), " vino "}}
	if flash != "" {
		right = paneLine{{style(pRed, -1, "b"), " ✖ " + fit(flash, cols/2) + " "}}
	}
	// Fit left hints into cols-right-1.
	room := cols - right.width() - 1
	left = truncateSegs(left, room)
	row := &tuiRow{}
	for _, s := range left {
		row.add(mergeBar(s.sgr), s.text)
	}
	row.fill(bg256(pBarBg), cols-row.width-right.width())
	row.b.WriteString(rightSeg(right))
	row.width += right.width()
	row.padTo(cols)
	return row.String()
}

// mergeBar makes a segment carry the footer bar background where it has none.
func mergeBar(sgr string) string {
	if sgr == "" {
		return bg256(pBarBg)
	}
	// insert the bar background after any leading SGR sequences
	if !tuiColors {
		return sgr
	}
	return sgr + bg256(pBarBg)
}

// rightSeg renders the right-aligned footer item (flash or brand), restoring
// the bar background around it.
func rightSeg(right paneLine) string {
	var b strings.Builder
	for _, s := range right {
		b.WriteString(colReset)
		b.WriteString(s.sgr)
		b.WriteString(s.text)
		b.WriteString(colReset)
	}
	return b.String()
}

// buildFrame renders the complete screen as exactly rows strings of cols cells
// each (ANSI styling included), and returns the layout for mouse hit-testing.
func (t *tuiState) buildFrame(cols, rows int) ([]string, layout) {
	now := time.Now()
	focus := t.focus()
	order := t.m.orderSnapshot()
	var gens []*ctlGen
	for _, id := range order {
		if cg, err := t.m.gen(id); err == nil {
			gens = append(gens, cg)
		}
	}
	t.mu.Lock()
	flash := t.flash
	if flash != "" && now.After(t.flashUntil) {
		flash = ""
	}
	t.mu.Unlock()

	lop := layout{cols: cols, rows: rows, tabY: 1, footerY: rows - 1}
	frame := make([]string, 0, rows)
	frame = append(frame, t.buildHeader(cols, gens, now))
	tabRow, tabHits := t.buildTabs(cols, focus, gens)
	lop.tabHits = tabHits
	frame = append(frame, tabRow)

	bodyY := 2
	bodyH := rows - 3
	if bodyH < 3 {
		bodyH = 3
	}
	split := cols >= 88
	var consoleRect, rightRect rect
	var consoleRows, rightRows []string
	if split {
		cw := cols * 42 / 100
		if cw < 42 {
			cw = 42
		}
		if cw > 64 {
			cw = 64
		}
		consoleRect = rect{0, bodyY, cw - 1, bodyY + bodyH - 1}
		rightRect = rect{cw + 1, bodyY, cols - 1, bodyY + bodyH - 1}
		lop.console = consoleRect
		consoleRows = t.renderConsolePane(consoleRect, focus, &lop)
	} else {
		ch := bodyH / 3
		if ch < 5 {
			ch = 5
		}
		if ch > bodyH-3 {
			ch = bodyH - 3
		}
		if ch < 3 {
			ch = 3
		}
		consoleRect = rect{0, bodyY, cols - 1, bodyY + ch - 1}
		rightRect = rect{0, bodyY + ch, cols - 1, bodyY + bodyH - 1}
		lop.console = consoleRect
		consoleRows = t.renderConsolePane(consoleRect, focus, &lop)
	}
	// right side
	if len(gens) == 0 {
		rightRows = t.renderWelcome(rightRect, focus)
	} else if rightRect.h() >= 4 && rightRect.w() >= 8 {
		rightH := rightRect.h()
		areaH := rightH
		maxPanes := rightH / 4
		if maxPanes < 1 {
			maxPanes = 1
		}
		visible := gens
		hiddenHint := 0
		if len(gens) > maxPanes {
			areaH = rightH - 1 // reserve the "+N more" row
			maxPanes = areaH / 4
			if maxPanes < 1 {
				maxPanes = 1
			}
			vis := append([]*ctlGen(nil), gens[:maxPanes]...)
			hiddenHint = len(gens) - maxPanes
			if focus != 0 {
				found := false
				for _, cg := range vis {
					if cg.id == focus {
						found = true
						break
					}
				}
				if !found {
					for _, cg := range gens {
						if cg.id == focus {
							vis[len(vis)-1] = cg
							break
						}
					}
				}
			}
			visible = vis
		}
		n := len(visible)
		base := areaH / n
		rem := areaH - base*n
		y := rightRect.y0
		for i, cg := range visible {
			h := base
			if i < rem {
				h++
			}
			r := rect{rightRect.x0, y, rightRect.x1, y + h - 1}
			lop.modules = append(lop.modules, paneGeom{gen: cg.id, r: r})
			rightRows = append(rightRows, t.renderModulePane(cg, r, focus)...)
			y += h
		}
		if hiddenHint > 0 {
			r := &tuiRow{}
			r.add(style(pMuted, -1), fmt.Sprintf(" +%d more module(s) - click a tab above to focus one", hiddenHint))
			r.padTo(cols)
			rightRows = append(rightRows, r.String())
		}
	} else {
		// Too small for a pane: show one dim line in the right area.
		line := &tuiRow{}
		line.add(style(pMuted, -1), " modules: click a tab to focus")
		line.padTo(rightRect.w())
		rightRows = []string{line.String()}
	}

	// ---- compose body ----
	if split {
		rightW := rightRect.w()
		blank := strings.Repeat(" ", rightW)
		for i := 0; i < bodyH; i++ {
			left := strings.Repeat(" ", consoleRect.w())
			if i < len(consoleRows) {
				left = consoleRows[i]
			}
			right := blank
			if i < len(rightRows) {
				right = rightRows[i]
			}
			row := left + " " + right
			frame = append(frame, row)
		}
	} else {
		for i := range consoleRows {
			frame = append(frame, consoleRows[i])
		}
		for _, l := range rightRows {
			frame = append(frame, l)
		}
	}

	// footer
	frame = append(frame, t.buildFooter(cols, focus, gens, flash))

	// Normalise: exactly rows lines, each exactly cols cells (plain), padding
	// or truncating styled rows as needed.
	out := make([]string, 0, rows)
	for i := 0; i < rows; i++ {
		if i < len(frame) {
			out = append(out, padStyledRow(frame[i], cols))
		} else {
			out = append(out, strings.Repeat(" ", cols))
		}
	}
	return out, lop
}

// padStyledRow pads or truncates an ANSI-styled row to exactly cols cells
// (counting plain runes, keeping escape sequences intact).
func padStyledRow(s string, cols int) string {
	var b strings.Builder
	used := 0
	i := 0
	for i < len(s) && used < cols {
		if s[i] == 0x1b {
			j := i + 1
			if j < len(s) && s[j] == '[' {
				j++
				for j < len(s) && !(s[j] >= 0x40 && s[j] <= 0x7e) {
					j++
				}
				if j < len(s) {
					j++
				}
			} else {
				j++
			}
			b.WriteString(s[i:j])
			i = j
			continue
		}
		// copy one UTF-8 rune, counting its display width
		r, size := utf8.DecodeRuneInString(s[i:])
		rw := runeWidth(r)
		if rw == 0 {
			b.WriteString(s[i : i+size])
			i += size
			continue
		}
		if used+rw > cols {
			break
		}
		b.WriteString(s[i : i+size])
		i += size
		used += rw
	}
	if used < cols {
		b.WriteString(strings.Repeat(" ", cols-used))
	}
	return b.String()
}

// Render builds and writes one full screen frame.
func (t *tuiState) Render() {
	cols, rows := t.term.Size()
	if cols < 40 {
		cols = 40
	}
	if rows < 12 {
		rows = 12
	}
	frame, lop := t.buildFrame(cols, rows)
	t.mu.Lock()
	t.lastLayout = lop
	sizeChanged := t.lastCols != cols || t.lastRows != rows
	t.lastCols, t.lastRows = cols, rows
	t.mu.Unlock()
	var b strings.Builder
	if sizeChanged {
		b.WriteString("\x1b[2J")
	}
	b.WriteString("\x1b[H")
	for i, l := range frame {
		b.WriteString(l)
		if i != len(frame)-1 {
			b.WriteString("\r\n")
		}
	}
	_, _ = t.term.Write([]byte(b.String()))
}

// runInteractive runs the full-screen console on term until the user exits
// (quit/exit, Ctrl+D on an empty command line, or an input error). The host
// exits only because it decided to; modules still running simply end with the
// process.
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

// sanitizeLine makes arbitrary module output safe to place inside a pane row:
// escape sequences are stripped and control characters are dropped (tabs
// become a space).
func sanitizeLine(s string) string {
	if !strings.ContainsAny(s, "\x1b\t\r") {
		// Fast path: reject only other control bytes.
		for i := 0; i < len(s); i++ {
			if s[i] < 0x20 || s[i] == 0x7f {
				goto slow
			}
		}
		return s
	}
slow:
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
