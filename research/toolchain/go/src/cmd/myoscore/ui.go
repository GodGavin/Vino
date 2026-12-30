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

	// Drag hit boxes (all -1 / empty when not applicable, e.g. maximized).
	vDivX   int   // split layout: gap column between console and modules
	hDivTop int   // stacked layout: bottom border row of the console pane
	hDivBot int   // stacked layout: top border row of the module area
	modDivs []int // bottom border row of each visible module pane except the last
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

// selection is a text selection inside one pane. rows is a snapshot of the
// pane's visible content rows (plain text, padded to the pane's inner width)
// taken when the drag started; anchor/current positions are row and display
// column coordinates inside those rows.
type selection struct {
	gen    uint64
	rows   []string
	width  int
	aR, aC int
	bR, bC int
	active bool
}

func (sel *selection) norm() (r0, c0, r1, c1 int) {
	r0, c0, r1, c1 = sel.aR, sel.aC, sel.bR, sel.bC
	if r0 > r1 || (r0 == r1 && c0 > c1) {
		r0, c0, r1, c1 = r1, c1, r0, c0
	}
	return
}

// text extracts the selected text, one line per selected row, trailing padding
// trimmed.
func (sel *selection) text() string {
	if sel == nil || len(sel.rows) == 0 {
		return ""
	}
	r0, c0, r1, c1 := sel.norm()
	if r0 < 0 {
		r0 = 0
	}
	if r1 >= len(sel.rows) {
		r1 = len(sel.rows) - 1
	}
	var out []string
	for r := r0; r <= r1; r++ {
		lo, hi := 0, sel.width
		if r == r0 {
			lo = c0
		}
		if r == r1 {
			hi = c1
		}
		if lo < 0 {
			lo = 0
		}
		if hi > sel.width {
			hi = sel.width
		}
		out = append(out, sliceCols(sel.rows[r], lo, hi))
	}
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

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

	// Layout tuning (changed by dragging dividers / double-click zoom).
	consoleFrac  float64 // console width fraction in the split layout (0 = default)
	stackFrac    float64 // console height fraction in the stacked layout (0 = default)
	modHeights   []int   // explicit heights of the visible module panes (nil = auto)
	maximizedOn  bool    // a pane is zoomed to the whole body
	maximizedGen uint64  // pane that is zoomed (0 = console)
	dragKind     int     // 0 none, 1 console|modules divider, 2 stacked divider, 3 module divider
	dragIdx      int     // module divider index for dragKind 3
	dragStartX   int
	dragStartY   int
	dragStartH   []int
	lastClickAt  time.Time
	lastClickGen uint64

	// Clipboard / selection state.
	notice      string
	noticeUntil time.Time
	sel         *selection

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

// onGenUnmapped removes an unmapped generation from the panes: a pane that had
// focus returns focus to the console, its zoom/scroll/selection state is
// dropped. The tab and pane disappear on the next render.
func (t *tuiState) onGenUnmapped(gen uint64) {
	t.mu.Lock()
	if t.focusGen == gen {
		t.focusGen = 0
	}
	if t.maximizedOn && t.maximizedGen == gen {
		t.maximizedOn = false
	}
	delete(t.moduleScroll, gen)
	if t.sel != nil && t.sel.gen == gen {
		t.sel = nil
	}
	t.mu.Unlock()
	t.notifyRender()
}

func (t *tuiState) setFocus(gen uint64) {
	t.mu.Lock()
	t.focusGen = gen
	if t.maximizedOn && t.maximizedGen != gen {
		t.maximizedOn = false
	}
	t.mu.Unlock()
	t.notifyRender()
}

// setMaximized toggles "zoom" for a pane (0 = console, otherwise a generation
// id): the pane fills the whole body, the tab strip stays usable. Double-click
// a pane or its tab to toggle; focusing another pane restores the layout.
func (t *tuiState) setMaximized(gen uint64) {
	t.mu.Lock()
	if t.maximizedOn && t.maximizedGen == gen {
		t.maximizedOn = false
	} else {
		t.maximizedOn = true
		t.maximizedGen = gen
		t.focusGen = gen
	}
	t.mu.Unlock()
	t.notifyRender()
}

// unmaximize restores the split layout if a pane is zoomed.
func (t *tuiState) unmaximize() {
	t.mu.Lock()
	was := t.maximizedOn
	t.maximizedOn = false
	t.mu.Unlock()
	if was {
		t.notifyRender()
	}
}

// maximized reports the zoomed pane: (on, generation) with 0 = console.
func (t *tuiState) maximized() (bool, uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.maximizedOn, t.maximizedGen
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
	// Only mapped generations have a pane/tab; skip unmapped ones.
	vis := make([]uint64, 0, len(order))
	for _, id := range order {
		if cg, err := t.m.gen(id); err == nil && !cg.unmapped {
			vis = append(vis, id)
		}
	}
	order = vis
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
	case EvPaste:
		t.pasteText(ev.Text)
	}
}

func (t *tuiState) handleMouse(me MouseEvent) {
	switch me.Action {
	case MousePress:
		if me.Button != 0 {
			return
		}
		if t.tryStartDrag(me.X, me.Y) {
			return
		}
		if gen, ok := t.paneAt(me.X, me.Y); ok {
			t.mu.Lock()
			now := time.Now()
			dbl := !t.lastClickAt.IsZero() && now.Sub(t.lastClickAt) < 450*time.Millisecond && t.lastClickGen == gen
			t.lastClickAt = now
			t.lastClickGen = gen
			t.mu.Unlock()
			if dbl {
				// Double-click a pane (or its tab) to zoom it.
				t.clearSelection()
				t.setMaximized(gen)
				return
			}
			t.setFocus(gen)
			if gen != 0 && t.isTabHit(me.X, me.Y) {
				t.clearSelection()
				return
			}
			// Pressing inside a pane starts a text selection; dragging copies
			// the selected text to the clipboard on release.
			t.beginSelection(gen, me.X, me.Y)
		}
	case MouseDrag:
		t.dragTo(me.X, me.Y)
	case MouseRelease:
		t.mu.Lock()
		kind := t.dragKind
		t.dragKind = 0
		t.dragStartH = nil
		sel := t.sel
		t.mu.Unlock()
		if kind == 4 && sel != nil && sel.active {
			t.copySelectionText(sel.text())
		}
	case MouseWheelUp:
		t.scrollAt(me.X, me.Y, 3) // scroll back (towards earlier lines)
	case MouseWheelDown:
		t.scrollAt(me.X, me.Y, -3)
	}
}

// isTabHit reports whether (x, y) is on the tab strip.
func (t *tuiState) isTabHit(x, y int) bool {
	t.mu.Lock()
	l := t.lastLayout
	t.mu.Unlock()
	return y == l.tabY
}

// tryStartDrag checks whether (x, y) is on a pane divider; if so it starts a
// resize drag and reports true.
func (t *tuiState) tryStartDrag(x, y int) bool {
	t.mu.Lock()
	l := t.lastLayout
	t.mu.Unlock()
	if l.cols == 0 {
		return false
	}
	// Vertical divider between the console pane and the module column.
	if l.vDivX >= 0 && y >= 2 && y <= l.rows-2 && x >= l.vDivX-1 && x <= l.vDivX+1 {
		t.mu.Lock()
		t.dragKind = 1
		t.dragStartX, t.dragStartY = x, y
		t.mu.Unlock()
		return true
	}
	// Stacked layout: horizontal divider between console and modules.
	if l.hDivTop >= 0 && (y == l.hDivTop || y == l.hDivBot) {
		t.mu.Lock()
		t.dragKind = 2
		t.dragStartX, t.dragStartY = x, y
		t.mu.Unlock()
		return true
	}
	// Dividers between stacked module panes.
	for i, row := range l.modDivs {
		if (y == row || y == row+1) && x >= l.modules[0].r.x0 && x <= l.modules[0].r.x1 {
			hs := make([]int, len(l.modules))
			for k, mg := range l.modules {
				hs[k] = mg.r.h()
			}
			t.mu.Lock()
			t.dragKind = 3
			t.dragIdx = i
			t.dragStartX, t.dragStartY = x, y
			t.dragStartH = hs
			t.mu.Unlock()
			return true
		}
	}
	return false
}

// dragTo updates the layout while a divider is being dragged.
func (t *tuiState) dragTo(x, y int) {
	t.mu.Lock()
	kind, idx, startX, startY, startH := t.dragKind, t.dragIdx, t.dragStartX, t.dragStartY, t.dragStartH
	maxOn, maxGen := t.maximizedOn, t.maximizedGen
	l := t.lastLayout
	t.mu.Unlock()
	if maxOn && maxGen != 0 || maxOn && maxGen == 0 {
		_ = maxOn
		return // zoomed: no dividers
	}
	cols, rows := l.cols, l.rows
	if cols == 0 {
		return
	}
	bodyH := rows - 3
	if bodyH < 3 {
		bodyH = 3
	}
	clamp := func(v, lo, hi int) int {
		if v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}
	switch kind {
	case 1: // vertical divider: console width
		cw := clamp(x, 24, cols-24)
		if cols < 48 {
			return
		}
		t.mu.Lock()
		t.consoleFrac = float64(cw) / float64(cols)
		t.mu.Unlock()
	case 2: // stacked divider: console height
		bodyY := l.console.y0
		ch := clamp(y-bodyY, 5, bodyH-6)
		if bodyH < 11 {
			return
		}
		t.mu.Lock()
		t.stackFrac = float64(ch) / float64(bodyH)
		t.mu.Unlock()
	case 4: // text selection inside a pane
		t.mu.Lock()
		sel := t.sel
		t.mu.Unlock()
		if sel == nil {
			return
		}
		if r, c, ok := t.contentPosClamped(sel.gen, x, y); ok {
			t.mu.Lock()
			sel.bR, sel.bC = r, c
			if r != sel.aR || c != sel.aC {
				sel.active = true
			}
			t.mu.Unlock()
			t.notifyRender()
		}
		return
	case 3: // divider between two module panes
		if idx < 0 || idx+1 >= len(startH) {
			return
		}
		combined := startH[idx] + startH[idx+1]
		delta := y - startY
		newHi := clamp(startH[idx]+delta, 4, combined-4)
		if r, ok := t.moduleRect(l.modules[idx].gen); ok {
			_ = r
		}
		hs := append([]int(nil), startH...)
		hs[idx] = newHi
		hs[idx+1] = combined - newHi
		t.mu.Lock()
		t.modHeights = hs
		t.mu.Unlock()
	default:
		return
	}
	_ = startX
	t.notifyRender()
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

func (t *tuiState) scrollPane(gen uint64, delta int) {
	if gen == 0 {
		t.mu.Lock()
		l := t.lastLayout
		t.mu.Unlock()
		rows := l.consoleLogRows
		if rows < 1 {
			rows = 1
		}
		maxScroll := t.consoleWrappedRows() - rows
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
	width := 40
	if r, ok := t.moduleRect(gen); ok {
		rows = r.h() - 2
		width = r.w() - 2
	}
	if rows < 1 {
		rows = 1
	}
	if width < 1 {
		width = 1
	}
	maxScroll := moduleWrappedRows(cg, width) - rows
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

// consoleWrapWidth is the text width inside the console pane.
func (t *tuiState) consoleWrapWidth() int {
	t.mu.Lock()
	l := t.lastLayout
	t.mu.Unlock()
	w := l.console.w() - 2
	if w < 1 {
		w = 40
	}
	return w
}

// consoleWrappedRows returns the number of display rows the console log takes
// after soft-wrapping at the console pane width.
func (t *tuiState) consoleWrappedRows() int {
	lines, _, _, _ := t.consoleSnapshot()
	width := t.consoleWrapWidth()
	n := 0
	for _, line := range lines {
		n += wrapRowCount(sanitizeLine(line), width)
	}
	return n
}

// moduleWrappedRows returns the number of display rows a module's output takes
// after soft-wrapping at the given inner width.
func moduleWrappedRows(cg *ctlGen, width int) int {
	if width < 1 {
		width = 1
	}
	lines := moduleSnapshot(cg)
	n := 0
	for _, line := range lines {
		n += wrapRowCount(sanitizeLine(line), width)
	}
	return n
}

// tailWrappedRows builds the wrapped display rows of lines, keeping only the
// last rowsNeeded rows after skipping scroll rows from the tail.
func tailWrappedRows(lines []string, width, rowsNeeded, scroll int, styleOf func(string) string) []paneLine {
	if rowsNeeded < 0 {
		rowsNeeded = 0
	}
	all := make([]paneLine, 0, len(lines)+8)
	for _, line := range lines {
		clean := sanitizeLine(line)
		st := styleOf(line)
		for _, chunk := range wrapWidth(clean, width) {
			all = append(all, paneLine{{st, chunk}})
		}
	}
	total := len(all)
	maxScroll := total - rowsNeeded
	if maxScroll < 0 {
		maxScroll = 0
	}
	if scroll > maxScroll {
		scroll = maxScroll
	}
	if scroll < 0 {
		scroll = 0
	}
	end := total - scroll
	if end < 0 {
		end = 0
	}
	start := end - rowsNeeded
	if start < 0 {
		start = 0
	}
	return all[start:end]
}

func (t *tuiState) handleKey(k []byte) {
	s := string(k)
	focus := t.focus()
	// Clipboard shortcuts work in every pane: Ctrl+Insert / Ctrl+Shift+C copy
	// the selection (or the focused pane's visible text); Ctrl+V / Shift+Insert
	// paste into the console input line or the focused module's stdin.
	if s == keyCopy {
		t.copyFocused()
		return
	}
	if s == keyPaste {
		t.pasteClipboard()
		return
	}
	// Esc: restore a zoomed pane, else drop the text selection.
	if s == keyEsc {
		if on, _ := t.maximized(); on {
			t.unmaximize()
			return
		}
		if t.hasSelection() {
			t.clearSelection()
			return
		}
	}
	// Tab: in the console (while editing) complete commands / paths / help
	// topics; otherwise (and in module panes) cycle pane focus. Ctrl+] and
	// Shift+Tab always cycle focus.
	switch s {
	case "\x1d":
		t.cycleFocus(1)
		return
	case keyShiftTab:
		t.cycleFocus(-1)
		return
	case keyTab:
		if focus == 0 {
			t.mu.Lock()
			editing := len(t.input) > 0 || t.cursor > 0
			t.mu.Unlock()
			if editing {
				t.completeConsole()
				return
			}
		}
		t.cycleFocus(1)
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
	// Any other key clears a text selection.
	t.clearSelection()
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
	case "\x04": // Ctrl+D: on an empty console line exits only when no modules are loaded; with modules loaded it explains how to send EOF to a module
		t.mu.Lock()
		empty := len(t.input) == 0
		t.mu.Unlock()
		if empty {
			if t.m != nil && t.m.loadedCount() > 0 {
				t.setNotice("Ctrl+D closes a module's stdin - click its pane (or Tab to focus it) and press Ctrl+D, or run 'eof <id>'; type 'quit' to exit the host")
			} else {
				t.requestQuit()
			}
		}
	case "\x0c": // Ctrl+L: clear console log
		t.clearConsoleLog()
		t.setNotice("console cleared")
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
	// Running a command jumps the console log back to the tail so its result is
	// visible even if the user had scrolled up to read earlier output.
	t.consoleScroll = 0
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
	t.notice = ""
	t.mu.Unlock()
	t.notifyRender()
}

// setNotice shows a short green status line (copy/paste/completion feedback)
// in the footer for a few seconds.
func (t *tuiState) setNotice(msg string) {
	t.mu.Lock()
	t.notice = msg
	t.noticeUntil = time.Now().Add(8 * time.Second)
	t.flash = ""
	t.mu.Unlock()
	t.notifyRender()
}

// clearConsoleLog empties the management console pane (the `clear` command and
// Ctrl+L).
func (t *tuiState) clearConsoleLog() {
	t.mu.Lock()
	t.console = nil
	t.consolePartial = nil
	t.consoleScroll = 0
	t.sel = nil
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
		t.setNotice(fmt.Sprintf("gen %d: stdin closed (EOF); a module that reads stdin finishes, others keep running", gen))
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

// clampInt clamps v to [lo, hi].
func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// padPlainText pads or truncates s to exactly width display cells.
func padPlainText(s string, width int) string {
	if width <= 0 {
		return ""
	}
	s = truncateWidth(s, width)
	if w := textWidth(s); w < width {
		s += strings.Repeat(" ", width-w)
	}
	return s
}

// sliceCols extracts the text occupying display columns [lo, hi) of a row.
func sliceCols(line string, lo, hi int) string {
	if hi <= lo {
		return ""
	}
	var b strings.Builder
	col := 0
	for _, r := range line {
		w := runeWidth(r)
		if w == 0 {
			if col >= lo && col < hi {
				b.WriteRune(r)
			}
			continue
		}
		if col >= lo && col < hi {
			b.WriteRune(r)
		}
		col += w
		if col >= hi {
			break
		}
	}
	return strings.TrimRight(b.String(), " ")
}

// highlightCols rebuilds one pane row with columns [lo, hi) highlighted.
func highlightCols(line paneLine, lo, hi int) paneLine {
	if hi <= lo {
		return line
	}
	out := make(paneLine, 0, len(line)+4)
	col := 0
	for _, sg := range line {
		var b strings.Builder
		flush := func() {
			if b.Len() > 0 {
				out = append(out, seg{sg.sgr, b.String()})
				b.Reset()
			}
		}
		for _, r := range sg.text {
			w := runeWidth(r)
			if w == 0 {
				b.WriteRune(r)
				continue
			}
			if col >= lo && col < hi {
				flush()
				out = append(out, seg{style(pWhite, pAccent, "b"), string(r)})
			} else {
				b.WriteRune(r)
			}
			col += w
		}
		flush()
	}
	return out
}

// highlightSelection overlays the current text selection onto a pane's content
// rows (gen identifies the pane; 0 = console).
func (t *tuiState) highlightSelection(lines []paneLine, gen uint64) []paneLine {
	t.mu.Lock()
	sel := t.sel
	t.mu.Unlock()
	if sel == nil || !sel.active || sel.gen != gen {
		return lines
	}
	r0, c0, r1, c1 := sel.norm()
	for row := 0; row < len(lines); row++ {
		if row < r0 || row > r1 {
			continue
		}
		lo, hi := 0, sel.width
		if row == r0 {
			lo = c0
		}
		if row == r1 {
			hi = c1
		}
		lines[row] = highlightCols(lines[row], lo, hi)
	}
	return lines
}

// capturePaneRows snapshots the visible plain-text content rows of a pane
// (console: log rows without the input line; module: output rows).
func (t *tuiState) capturePaneRows(gen uint64) ([]string, int, bool) {
	t.mu.Lock()
	l := t.lastLayout
	t.mu.Unlock()
	if gen == 0 {
		w := l.console.w() - 2
		logRows := l.consoleLogRows
		if w < 1 || logRows < 1 {
			return nil, 0, false
		}
		lines, scroll, _, _ := t.consoleSnapshot()
		content := tailWrappedRows(lines, w, logRows, scroll, consoleLineStyle)
		rows := make([]string, 0, logRows)
		for _, pl := range content {
			rows = append(rows, padPlainText(pl.plain(), w))
		}
		for len(rows) < logRows {
			rows = append(rows, strings.Repeat(" ", w))
		}
		return rows, w, true
	}
	r, ok := t.moduleRect(gen)
	if !ok || r.w() < 3 || r.h() < 3 {
		return nil, 0, false
	}
	cg, err := t.m.gen(gen)
	if err != nil || cg.vt == nil {
		return nil, 0, false
	}
	w := r.w() - 2
	rowsN := r.h() - 2
	lines := moduleSnapshot(cg)
	t.mu.Lock()
	scroll := t.moduleScroll[gen]
	t.mu.Unlock()
	content := tailWrappedRows(lines, w, rowsN, scroll, func(string) string { return "" })
	rows := make([]string, 0, rowsN)
	for _, pl := range content {
		rows = append(rows, padPlainText(pl.plain(), w))
	}
	for len(rows) < rowsN {
		rows = append(rows, strings.Repeat(" ", w))
	}
	return rows, w, true
}

// contentPos maps a cell to (row, col) inside a pane's content area.
func (t *tuiState) contentPos(gen uint64, x, y int) (int, int, bool) {
	t.mu.Lock()
	l := t.lastLayout
	t.mu.Unlock()
	var r rect
	var rows, w int
	if gen == 0 {
		if !l.console.contains(x, y) {
			return 0, 0, false
		}
		r = l.console
		rows = l.consoleLogRows
		w = r.w() - 2
	} else {
		rr, ok := t.moduleRect(gen)
		if !ok {
			return 0, 0, false
		}
		r = rr
		rows = r.h() - 2
		w = r.w() - 2
	}
	row := y - (r.y0 + 1)
	col := x - (r.x0 + 1)
	if row < 0 || row >= rows || col < 0 || col >= w {
		return 0, 0, false
	}
	return row, col, true
}

// contentPosClamped is contentPos with the coordinates clamped to the pane's
// content area (used while dragging a selection beyond the pane).
func (t *tuiState) contentPosClamped(gen uint64, x, y int) (int, int, bool) {
	t.mu.Lock()
	l := t.lastLayout
	t.mu.Unlock()
	var r rect
	var rows, w int
	if gen == 0 {
		if l.console.w() < 3 || l.consoleLogRows < 1 {
			return 0, 0, false
		}
		r = l.console
		rows = l.consoleLogRows
		w = r.w() - 2
	} else {
		rr, ok := t.moduleRect(gen)
		if !ok || rr.w() < 3 || rr.h() < 3 {
			return 0, 0, false
		}
		r = rr
		rows = r.h() - 2
		w = r.w() - 2
	}
	row := clampInt(y-(r.y0+1), 0, rows-1)
	col := clampInt(x-(r.x0+1), 0, w-1)
	return row, col, true
}

// beginSelection starts a text selection in a pane at cell (x, y).
func (t *tuiState) beginSelection(gen uint64, x, y int) {
	row, col, ok := t.contentPos(gen, x, y)
	if !ok {
		t.clearSelection()
		return
	}
	rows, w, ok := t.capturePaneRows(gen)
	if !ok || len(rows) == 0 {
		t.clearSelection()
		return
	}
	sel := &selection{gen: gen, rows: rows, width: w, aR: row, aC: col, bR: row, bC: col}
	t.mu.Lock()
	t.sel = sel
	t.dragKind = 4
	t.mu.Unlock()
	t.notifyRender()
}

func (t *tuiState) hasSelection() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sel != nil && t.sel.active
}

func (t *tuiState) clearSelection() {
	t.mu.Lock()
	had := t.sel != nil
	t.sel = nil
	if t.dragKind == 4 {
		t.dragKind = 0
	}
	t.mu.Unlock()
	if had {
		t.notifyRender()
	}
}

// copySelectionText writes text to the clipboard and shows a notice.
func (t *tuiState) copySelectionText(text string) {
	text = strings.TrimRight(text, "\n")
	if strings.TrimSpace(text) == "" {
		t.setNotice("nothing selected to copy")
		return
	}
	if copyToClipboard(text) {
		t.setNotice(fmt.Sprintf("copied %d chars", len([]rune(text))))
	} else {
		// The system clipboard is unavailable (locked/headless session): the
		// text is kept in the in-console clipboard so Ctrl+V still works here.
		t.setNotice(fmt.Sprintf("copied %d chars (console clipboard)", len([]rune(text))))
	}
}

// copyFocused copies the current text selection, or the focused pane's visible
// text when nothing is selected (Ctrl+Insert / Ctrl+Shift+C).
func (t *tuiState) copyFocused() {
	t.mu.Lock()
	sel := t.sel
	t.mu.Unlock()
	if sel != nil && sel.active {
		t.copySelectionText(sel.text())
		return
	}
	gen := t.focus()
	rows, _, ok := t.capturePaneRows(gen)
	if !ok || len(rows) == 0 {
		t.setNotice("nothing to copy")
		return
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, strings.TrimRight(r, " "))
	}
	t.copySelectionText(strings.Join(out, "\n"))
}

// pasteClipboard pastes the system clipboard (Ctrl+V / Shift+Insert), falling
// back to the in-console clipboard when the system clipboard is unavailable.
func (t *tuiState) pasteClipboard() {
	text, system := pasteFromClipboardText()
	if text == "" {
		if runtime.GOOS == "windows" {
			t.setNotice("clipboard is empty or unreadable")
		} else {
			t.setNotice("paste with the terminal (Ctrl+Shift+V / Cmd+V); Ctrl+V pastes what you copied here")
		}
		return
	}
	if !system {
		t.setNotice("pasting from the console clipboard (system clipboard unavailable)")
	}
	t.pasteText(text)
}

// pasteText inserts pasted text: into the console input line (newlines become
// spaces) or into the focused module's stdin (newlines kept as line breaks).
func (t *tuiState) pasteText(text string) {
	if text == "" {
		return
	}
	focus := t.focus()
	if focus == 0 {
		s := strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\t", "  ").Replace(text)
		rs := []rune(s)
		t.mu.Lock()
		if room := 2048 - len(t.input); room < len(rs) {
			if room < 0 {
				room = 0
			}
			rs = rs[:room]
		}
		cur := t.cursor
		if cur > len(t.input) {
			cur = len(t.input)
		}
		ni := make([]rune, 0, len(t.input)+len(rs))
		ni = append(ni, t.input[:cur]...)
		ni = append(ni, rs...)
		ni = append(ni, t.input[cur:]...)
		t.input = ni
		t.cursor = cur + len(rs)
		t.mu.Unlock()
		t.notifyRender()
		t.setNotice(fmt.Sprintf("pasted %d chars", len(rs)))
		return
	}
	vt := t.m.vtOf(focus)
	if vt == nil {
		return
	}
	s := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
	vt.Feed([]byte(s))
	t.notifyRender()
	t.setNotice(fmt.Sprintf("pasted %d chars -> gen %d stdin", len([]rune(s)), focus))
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

// genLabel returns the display label of a generation: its module name (the Go
// module path stored in the image, e.g. "myos/wecron") when the host reports
// one, otherwise the short entry name (fake hosts and legacy images).
func genLabel(cg *ctlGen) string {
	if cg.moduleName != "" {
		return cg.moduleName
	}
	return shortEntry(cg.entryName)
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
	case strings.HasPrefix(line, "• "):
		return style(pMuted, -1)
	case strings.HasPrefix(line, "▸ "):
		return style(pPurple, -1, "b")
	case strings.HasPrefix(line, "  usage:"):
		return style(pCyan, -1)
	case strings.HasPrefix(line, "  example:"):
		return style(pGreen, -1)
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

func (t *tuiState) renderConsolePane(r rect, focus uint64, lop *layout) []string {
	logRows := r.h() - 3 // inner rows minus the input row
	if logRows < 1 {
		logRows = 1
	}
	lop.consoleLogRows = logRows
	width := r.w() - 2
	if width < 1 {
		width = 1
	}
	lines, scroll, input, cursor := t.consoleSnapshot()
	// Soft-wrap long lines (e.g. image-sha256=..., entry name=..., help text)
	// so nothing is cut off at the pane edge.
	content := tailWrappedRows(lines, width, logRows, scroll, consoleLineStyle)
	// Clamp the stored scroll offset to the wrapped row count.
	total := t.consoleWrappedRows()
	maxScroll := total - logRows
	if maxScroll < 0 {
		maxScroll = 0
	}
	if scroll > maxScroll {
		scroll = maxScroll
		t.mu.Lock()
		t.consoleScroll = scroll
		t.mu.Unlock()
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
			hint := "click or Tab: commands"
			if focus != 0 {
				hint = fmt.Sprintf("click or Tab: commands | keys -> gen %d stdin", focus)
			}
			inLine = append(inLine, seg{style(pDim, -1), hint})
		}
	}
	content = t.highlightSelection(content, 0)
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

func (t *tuiState) renderModulePane(cg *ctlGen, r rect, focus uint64) []string {
	lines := moduleSnapshot(cg)
	rows := r.h() - 2
	if rows < 1 {
		rows = 1
	}
	width := r.w() - 2
	if width < 1 {
		width = 1
	}
	t.mu.Lock()
	scroll := t.moduleScroll[cg.id]
	t.mu.Unlock()
	total := moduleWrappedRows(cg, width)
	maxScroll := total - rows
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
	// Soft-wrap the module's output at the pane width so long lines are not cut.
	content := tailWrappedRows(lines, width, rows, scroll, func(string) string { return style(pText, -1) })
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
	content = t.highlightSelection(content, cg.id)

	glyph, label, gcol := t.moduleState(cg)
	title := paneLine{
		{style(gcol, -1, "b"), glyph + " "},
		{style(pWhite, -1, "b"), fmt.Sprintf("gen %d", cg.id)},
		{style(pMuted, -1), " • "},
		{style(pCyan, -1, "b"), genLabel(cg)},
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
		out = append(out, lrow{segs: paneLine{{style(pWhite, -1, "b"), "Vino 不是操作系统！"}}, center: true})
		out = append(out, lrow{segs: paneLine{{style(pMuted, -1), "native module host • one Go runtime • native machine-code modules"}}, center: true})
		out = append(out, lrow{segs: paneLine{{style(pMuted, -1), "原生模块宿主 • 单个 Go 运行时 • 原生机器码模块"}}, center: true})
		out = append(out, lrow{})
		out = append(out, plainRow("QUICK START • 快速上手", style(pPurple, -1, "b")))
		out = append(out, lrow{})
		out = append(out, hint(accent("  load mod98"), muted("       加载镜像 load an image (Tab)")))
		out = append(out, hint(accent("  start 1"), muted("          在独立 goroutine 运行 run in goroutine")))
		out = append(out, hint(accent("  click a pane"), muted("     点击面板输入 type into its stdin")))
		out = append(out, hint(accent("  Tab / click tab"), muted("  切换面板 switch • "), accent("wheel"), muted(" 滚动 scroll")))
		out = append(out, hint(accent("  drag a divider"), muted("   拖动分隔线 resize • "), accent("double-click"), muted(" 放大")))
		out = append(out, hint(accent("  help"), muted("             完整指南 full guide • "), accent("help <command>")))
		out = append(out, hint(accent("  Ctrl+D"), muted("           无模块时退出 exit when no modules are loaded")))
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

// buildHeader renders the top brand/stats row, including a prominent pill that
// says which pane currently receives keyboard input.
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
	focus := t.focus()
	focusName := "console"
	if focus != 0 {
		for _, cg := range gens {
			if cg.id == focus {
				focusName = fmt.Sprintf("gen %d %s", cg.id, genLabel(cg))
				break
			}
		}
	}
	mkLeft := func(full bool) *tuiRow {
		r := &tuiRow{}
		r.add(style(pBrandFg, pBrandBg, "b"), " Vino ")
		if focus == 0 {
			r.add(style(pAccentFg, pAccentBg, "b"), " keyboard ▸ console ")
		} else {
			r.add(style(231, pGreenBg, "b"), " keyboard ▸ "+focusName+" ")
		}
		if full {
			r.add(style(pMuted, -1), " native module host • "+runtime.Version()+" ")
		} else {
			r.add(style(pMuted, -1), " "+runtime.Version()+" ")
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
		text := fmt.Sprintf("%d %s", cg.id, genLabel(cg))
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

func (t *tuiState) buildFooter(cols int, focus uint64, gens []*ctlGen, flash, notice string) string {
	var left paneLine
	if focus == 0 {
		left = paneLine{
			{style(pAccent, -1, "b"), " Tab/click"}, {style(pMuted, -1), " complete/focus  "},
			{style(pAccent, -1, "b"), "^V"}, {style(pMuted, -1), " paste  "},
			{style(pAccent, -1, "b"), "^Ins"}, {style(pMuted, -1), " copy  "},
			{style(pAccent, -1, "b"), "drag"}, {style(pMuted, -1), " resize  "},
			{style(pAccent, -1, "b"), "dblclick"}, {style(pMuted, -1), " zoom  "},
			{style(pAccent, -1, "b"), "Enter"}, {style(pMuted, -1), " run  "},
			{style(pAccent, -1, "b"), "^D"}, {style(pMuted, -1), " exit  "},
			{style(pAccent, -1, "b"), "wheel"}, {style(pMuted, -1), " scroll"},
		}
	} else {
		name := ""
		for _, cg := range gens {
			if cg.id == focus {
				name = genLabel(cg)
				break
			}
		}
		left = paneLine{
			{style(pGreen, -1, "b"), fmt.Sprintf(" typing ▸ gen %d (%s)", focus, name)},
			{style(pMuted, -1), "  "},
			{style(pAccent, -1, "b"), "Enter"}, {style(pMuted, -1), " newline  "},
			{style(pAccent, -1, "b"), "Ctrl+D"}, {style(pMuted, -1), " EOF  "},
			{style(pAccent, -1, "b"), "drag"}, {style(pMuted, -1), " resize  "},
			{style(pAccent, -1, "b"), "dblclick"}, {style(pMuted, -1), " zoom  "},
			{style(pAccent, -1, "b"), "wheel"}, {style(pMuted, -1), " scroll  "},
			{style(pAccent, -1, "b"), "Tab"}, {style(pMuted, -1), " focus"},
		}
	}
	right := paneLine{{style(pBrandFg, pBrandBg, "b"), " vino "}}
	if notice != "" {
		right = paneLine{{style(pGreen, -1, "b"), " ✔ " + fit(notice, cols/2) + " "}}
	} else if flash != "" {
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

func (t *tuiState) buildFrame(cols, rows int) ([]string, layout) {
	now := time.Now()
	focus := t.focus()
	order := t.m.orderSnapshot()
	var gens []*ctlGen
	for _, id := range order {
		// Unmapped generations are gone from the panes and the tab strip; they
		// remain visible in 'list' (flags: unmapped).
		if cg, err := t.m.gen(id); err == nil && !cg.unmapped {
			gens = append(gens, cg)
		}
	}
	t.mu.Lock()
	flash := t.flash
	if flash != "" && now.After(t.flashUntil) {
		flash = ""
	}
	notice := t.notice
	if notice != "" && now.After(t.noticeUntil) {
		notice = ""
	}
	maxOn, maxGen := t.maximizedOn, t.maximizedGen
	conFrac, stackFrac := t.consoleFrac, t.stackFrac
	stored := append([]int(nil), t.modHeights...)
	t.mu.Unlock()

	lop := layout{cols: cols, rows: rows, tabY: 1, footerY: rows - 1, vDivX: -1, hDivTop: -1, hDivBot: -1}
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
	body := rect{0, bodyY, cols - 1, bodyY + bodyH - 1}

	// ---- zoomed pane (double-click): it fills the whole body ----
	if maxOn {
		if maxGen == 0 {
			lop.console = body
			frame = append(frame, t.renderConsolePane(body, focus, &lop)...)
		} else {
			var cg *ctlGen
			for _, g := range gens {
				if g.id == maxGen {
					cg = g
					break
				}
			}
			if cg == nil {
				maxOn = false
			} else {
				lop.modules = []paneGeom{{gen: cg.id, r: body}}
				frame = append(frame, t.renderModulePane(cg, body, focus)...)
			}
		}
	}
	if !maxOn {
		// ---- split (wide) or stacked (narrow) layout ----
		split := cols >= 88
		var consoleRect, rightRect rect
		if split {
			frac := conFrac
			if frac <= 0 {
				frac = 0.42
			}
			cw := int(float64(cols) * frac)
			if cw < 24 {
				cw = 24
			}
			if cw > cols-24 {
				cw = cols - 24
			}
			consoleRect = rect{0, bodyY, cw - 1, bodyY + bodyH - 1}
			rightRect = rect{cw + 1, bodyY, cols - 1, bodyY + bodyH - 1}
			lop.vDivX = cw
		} else {
			frac := stackFrac
			if frac <= 0 {
				frac = 1.0 / 3.0
			}
			ch := int(float64(bodyH) * frac)
			if ch < 5 {
				ch = 5
			}
			if ch > bodyH-6 {
				ch = bodyH - 6
			}
			if ch < 3 {
				ch = 3
			}
			consoleRect = rect{0, bodyY, cols - 1, bodyY + ch - 1}
			rightRect = rect{0, bodyY + ch, cols - 1, bodyY + bodyH - 1}
			lop.hDivTop = consoleRect.y1
			lop.hDivBot = rightRect.y0
		}
		lop.console = consoleRect
		consoleRows := t.renderConsolePane(consoleRect, focus, &lop)

		var rightRows []string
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
			// Heights: use the user's dragged heights when they still fit,
			// otherwise split the area evenly.
			var heights []int
			useStored := len(stored) == n
			if useStored {
				sum := 0
				for _, h := range stored {
					if h < 4 {
						useStored = false
						break
					}
					sum += h
				}
				if sum != areaH {
					useStored = false
				}
			}
			if useStored {
				heights = stored
			} else {
				heights = make([]int, n)
				base := areaH / n
				rem := areaH - base*n
				for i := range heights {
					heights[i] = base
					if i < rem {
						heights[i]++
					}
				}
				if len(stored) != 0 {
					t.mu.Lock()
					t.modHeights = nil
					t.mu.Unlock()
				}
			}
			y := rightRect.y0
			for i, cg := range visible {
				h := heights[i]
				r := rect{rightRect.x0, y, rightRect.x1, y + h - 1}
				lop.modules = append(lop.modules, paneGeom{gen: cg.id, r: r})
				rightRows = append(rightRows, t.renderModulePane(cg, r, focus)...)
				y += h
			}
			for i := 0; i+1 < len(lop.modules); i++ {
				lop.modDivs = append(lop.modDivs, lop.modules[i].r.y1)
			}
			if hiddenHint > 0 {
				r := &tuiRow{}
				r.add(style(pMuted, -1), fmt.Sprintf(" +%d more module(s) - click a tab above to focus one", hiddenHint))
				r.padTo(cols)
				rightRows = append(rightRows, r.String())
			}
		} else {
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
				frame = append(frame, left+" "+right)
			}
		} else {
			frame = append(frame, consoleRows...)
			frame = append(frame, rightRows...)
		}
	}

	frame = append(frame, t.buildFooter(cols, focus, gens, flash, notice))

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
