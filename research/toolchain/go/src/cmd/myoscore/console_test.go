// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package myoscore

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeHost emulates the loader for console tests. "Modules" are plain host
// functions executed through Manager.invoke (so they run on a goroutine tagged
// with the generation id, exactly like real module code) and use the host's
// fmt/os stdio, which the stdio hook routes to the generation's own VT.
type fakeHost struct {
	mu    sync.Mutex
	names map[uintptr]string
	next  uintptr
}

func (h *fakeHost) Load(path string) (string, uintptr, any, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.names == nil {
		h.names = map[uintptr]string{}
	}
	h.next++
	addr := 0x1000 + h.next
	name := "fake/" + path
	h.names[addr] = name
	return name, addr, name, nil
}

func (h *fakeHost) name(addr uintptr) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.names[addr]
}

func (h *fakeHost) Call(addr uintptr, a, b int) int {
	switch h.name(addr) {
	case "fake/printer":
		fmt.Println("printer-line-1")
		fmt.Fprintln(os.Stderr, "printer-line-2")
		return 7
	case "fake/echo":
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			fmt.Println("echo:" + sc.Text())
		}
		return 42
	case "fake/chatty":
		for i := 0; i < 40; i++ {
			fmt.Printf("chatty-line-%02d\n", i)
		}
		return 0
	case "fake/exit":
		fmt.Println("before-exit")
		os.Exit(5)
		fmt.Println("after-exit")
		return 1
	case "fake/panic":
		fmt.Println("before-panic")
		panic("fake boom")
	}
	return 0
}

func (h *fakeHost) Sym(token any, name string) (uintptr, bool) { return 0, false }
func (h *fakeHost) Unload(token any) error                     { return nil }
func (h *fakeHost) Hold(addr uintptr)                          {}
func (h *fakeHost) Drop(addr uintptr)                          {}

func setupTestHost(t *testing.T) *fakeHost {
	t.Helper()
	h := &fakeHost{}
	InstallStdioHook()
	oldExit := os.MyOSExitHook
	os.MyOSExitHook = func(code int) { panic(ModuleExitPanic{Code: code}) }
	t.Cleanup(func() {
		os.MyOSExitHook = oldExit
		setActiveManager(nil)
	})
	return h
}

// ---------------------------------------------------------------------------
// Line mode
// ---------------------------------------------------------------------------

// TestConsoleLineModeIOIsolation drives the management console in line mode
// with two modules: their stdin and stdout/stderr must stay fully separated
// (each module's output only appears prefixed with its own generation, each
// module's stdin only receives the input fed to it), while the management
// console output stays separate from both.
func TestConsoleLineModeIOIsolation(t *testing.T) {
	h := setupTestHost(t)
	var buf bytes.Buffer
	m := newManager(h)
	m.lineWriter = &buf
	setActiveManager(m)

	script := strings.Join([]string{
		"load printer",
		"load echo",
		"start 1",
		"wait 1",
		"start 2",
		"input 2 hello",
		"input 2 world",
		"eof 2",
		"wait 2",
		"list",
		"quit",
	}, "\n")
	m.runScript(strings.NewReader(script), true)
	out := buf.String()
	t.Logf("line-mode console output:\n%s", out)

	for _, want := range []string{
		"myos> load printer",
		"gen 1 loaded: fake/printer",
		"gen 2 loaded: fake/echo",
		"started gen 1: fake/printer",
		"[gen 1] printer-line-1",
		"[gen 1] printer-line-2",
		"gen 1 (fake/printer) finished: result=7",
		"wait gen 1: fake/printer() = 7",
		"started gen 2: fake/echo",
		"input gen 2: queued 6 bytes for its stdin",
		"[gen 2] echo:hello",
		"[gen 2] echo:world",
		"gen 2 (fake/echo) finished: result=42",
		"wait gen 2: fake/echo() = 42",
		"2   fake/echo",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("line-mode output missing %q", want)
		}
	}
	// Output separation: the printer's lines only carry gen 1's prefix, the
	// echo module's lines only gen 2's.
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "printer-line") && !strings.HasPrefix(line, "[gen 1] ") {
			t.Errorf("printer output leaked outside gen 1's stream: %q", line)
		}
		if strings.Contains(line, "echo:") && !strings.HasPrefix(line, "[gen 2] ") {
			t.Errorf("echo output leaked outside gen 2's stream: %q", line)
		}
		if strings.HasPrefix(line, "[gen 2] ") && strings.Contains(line, "printer") {
			t.Errorf("printer output appeared in gen 2's stream: %q", line)
		}
	}
}

// TestConsoleFaultIsolation checks that a module calling os.Exit or panicking
// is reported as an error for that generation only, and that the host keeps
// running and can still run other modules.
func TestConsoleFaultIsolation(t *testing.T) {
	h := setupTestHost(t)
	var buf bytes.Buffer
	m := newManager(h)
	m.lineWriter = &buf
	setActiveManager(m)

	script := strings.Join([]string{
		"load exit",
		"run 1",
		"load panic",
		"run 2",
		"load printer",
		"run 3",
		"quit",
	}, "\n")
	m.runScript(strings.NewReader(script), true)
	out := buf.String()
	t.Logf("fault-isolation console output:\n%s", out)

	for _, want := range []string{
		"[gen 1] before-exit",
		"error: gen 1 (fake/exit): module requested exit (code 5): ignored, host keeps running",
		"[gen 2] before-panic",
		"error: gen 2 (fake/panic): module panic: fake boom",
		"[gen 3] printer-line-1",
		"run gen 3: fake/printer() = 7",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("fault-isolation output missing %q", want)
		}
	}
	if strings.Contains(out, "after-exit") {
		t.Errorf("module continued after os.Exit: %q", out)
	}
}

// ---------------------------------------------------------------------------
// Full-screen console (TUI) fake terminal
// ---------------------------------------------------------------------------

// fakeTerm is a scripted Terminal for exercising the full-screen console
// without a real terminal: the test injects key / mouse / resize events and
// inspects the rendered ANSI frames captured by Write.
type fakeTerm struct {
	mu     sync.Mutex
	cols   int
	rows   int
	events chan Event
	out    bytes.Buffer
	raw    bool
}

func newFakeTerm(cols, rows int) *fakeTerm {
	return &fakeTerm{cols: cols, rows: rows, events: make(chan Event, 512)}
}

func (f *fakeTerm) Size() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cols, f.rows
}

func (f *fakeTerm) EnterRaw() error {
	f.mu.Lock()
	f.raw = true
	f.mu.Unlock()
	return nil
}

func (f *fakeTerm) LeaveRaw() {
	f.mu.Lock()
	f.raw = false
	f.mu.Unlock()
}

func (f *fakeTerm) Write(p []byte) (int, error) {
	f.mu.Lock()
	f.out.Write(p)
	f.mu.Unlock()
	return len(p), nil
}

func (f *fakeTerm) ReadEvents(dst []Event) (int, error) {
	ev, ok := <-f.events
	if !ok {
		return 0, io.EOF
	}
	dst[0] = ev
	return 1, nil
}

func (f *fakeTerm) send(ev Event) { f.events <- ev }

// key sends one key event with canonical bytes (e.g. "\r", "\x1b[A", "a").
func (f *fakeTerm) key(k string) { f.send(Event{Kind: EvKey, Key: []byte(k)}) }

// typeText sends each rune of s as a key event; '\n' becomes the Enter key.
func (f *fakeTerm) typeText(s string) {
	for _, r := range s {
		if r == '\n' {
			f.key(keyEnter)
		} else {
			f.key(string(r))
		}
	}
}

func (f *fakeTerm) click(x, y int) {
	f.send(Event{Kind: EvMouse, Mouse: MouseEvent{Action: MousePress, Button: 0, X: x, Y: y}})
	f.send(Event{Kind: EvMouse, Mouse: MouseEvent{Action: MouseRelease, Button: 0, X: x, Y: y}})
}

func (f *fakeTerm) wheel(x, y int, up bool) {
	action := MouseWheelDown
	if up {
		action = MouseWheelUp
	}
	f.send(Event{Kind: EvMouse, Mouse: MouseEvent{Action: action, X: x, Y: y}})
}

func (f *fakeTerm) resize(cols, rows int) {
	f.mu.Lock()
	f.cols, f.rows = cols, rows
	f.mu.Unlock()
	f.send(Event{Kind: EvResize})
}

func (f *fakeTerm) text() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.out.String()
}

// ---------------------------------------------------------------------------
// Frame helpers
// ---------------------------------------------------------------------------

var lastTerm *fakeTerm

func lastTermText() string {
	if lastTerm == nil {
		return ""
	}
	return lastTerm.text()
}

// stripANSI removes SGR/CSI escape sequences from s.
func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && !(s[j] >= 0x40 && s[j] <= 0x7e) {
				j++
			}
			if j < len(s) {
				j++
			}
			i = j
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// lastFrame returns the rows (still ANSI-styled) of the most recent frame.
func lastFrame(all string) []string {
	i := strings.LastIndex(all, "\x1b[H")
	if i < 0 {
		return nil
	}
	return strings.Split(all[i+3:], "\r\n")
}

// plainRows strips ANSI from each frame row.
func plainRows(rows []string) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = stripANSI(r)
	}
	return out
}

func framePlainText(rows []string) string { return strings.Join(plainRows(rows), "\n") }

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	// While a fake full-screen console is active the stdio hook routes host
	// os.Stdout writes (including testing's failure output) into the fake
	// console pane, so detach it before failing.
	setActiveManager(nil)
	t.Fatalf("timeout waiting for %s; last frame:\n%s", what, framePlainText(lastFrame(lastTermText())))
}

// paneText returns the plain text of the pane rectangle r from a styled frame.
func paneText(rows []string, r rect) string {
	var b strings.Builder
	for y := r.y0; y <= r.y1 && y < len(rows); y++ {
		line := []rune(stripANSI(rows[y]))
		x0, x1 := r.x0, r.x1
		if x0 < 0 {
			x0 = 0
		}
		if x1 >= len(line) {
			x1 = len(line) - 1
		}
		if x0 <= x1 {
			b.WriteString(string(line[x0 : x1+1]))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// findPane returns the rect of the module pane with the given generation id.
func findPane(l layout, gen uint64) (rect, bool) {
	for _, mg := range l.modules {
		if mg.gen == gen {
			return mg.r, true
		}
	}
	return rect{}, false
}

// findTab returns the tab hit box for a generation (0 = console).
func findTab(l layout, gen uint64) (tabHit, bool) {
	for _, th := range l.tabHits {
		if th.gen == gen {
			return th, true
		}
	}
	return tabHit{}, false
}

// ---------------------------------------------------------------------------
// Full-screen console tests
// ---------------------------------------------------------------------------

// newTUITest sets up a Manager + TUI wired to a fake terminal, with two
// finished/ready modules (printer and echo) loaded and started through the
// manager, and the console focused.
func newTUITest(t *testing.T, cols, rows int) (*fakeHost, *Manager, *fakeTerm, *tuiState) {
	t.Helper()
	h := setupTestHost(t)
	term := newFakeTerm(cols, rows)
	lastTerm = term
	// The frame-colour assertions need colors even when the test runner has
	// NO_COLOR/TERM=dumb set; the production rule is covered by the palette
	// initialisation.
	oldColors := tuiColors
	tuiColors = true
	t.Cleanup(func() { tuiColors = oldColors })
	m := newManager(h)
	var lineBuf bytes.Buffer
	m.lineWriter = &lineBuf
	setActiveManager(m)
	tui := newTUI(m, term)
	m.setTUI(tui)
	if err := term.EnterRaw(); err != nil {
		t.Fatal(err)
	}
	// Deliver events to the UI like the real input loop does; tests call
	// Render explicitly so frames are deterministic.
	go tui.inputLoop()
	t.Cleanup(func() {
		close(term.events)
		term.LeaveRaw()
	})
	return h, m, term, tui
}

func initFrame(t *testing.T, tui *tuiState, term *fakeTerm) []string {
	t.Helper()
	tui.Render()
	return lastFrame(term.text())
}

// TestFullScreenConsoleMultiplexer drives the full-screen console directly
// (Render + injected events): colored panels, click a pane/tab to focus, keys
// go only to the focused module's stdin, console commands run, keyboard Tab
// cycling, cursor editing and history.
func TestFullScreenConsoleMultiplexer(t *testing.T) {
	_, m, term, tui := newTUITest(t, 110, 32)
	for _, cmd := range []string{"load printer", "load echo", "start 1", "start 2"} {
		if err := m.exec(cmd); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
	}
	// printer finishes immediately; wait for its output to reach its VT.
	waitFor(t, "printer pane output", func() bool {
		rows := initFrame(t, tui, term)
		if r, ok := findPane(tui.lastLayout, 1); ok {
			return strings.Contains(paneText(rows, r), "printer-line-1")
		}
		return false
	})
	rows := initFrame(t, tui, term)
	plain := framePlainText(rows)

	// ---- colors: brand badge, tab bar, pane borders use 256-color SGR ----
	raw := term.text()
	if !strings.Contains(raw, "\x1b[38;5;") || !strings.Contains(raw, "\x1b[48;5;") {
		t.Errorf("rendered frames carry no 256-color styling")
	}

	// ---- header, tabs, footer ----
	for _, want := range []string{"Vino", "native module host", "0 console", "1 fake/printer", "2 fake/echo"} {
		if !strings.Contains(plain, want) {
			t.Errorf("frame missing %q", want)
		}
	}
	// Console pane + two module panes are all visible at once.
	conRect := tui.lastLayout.console
	r1, ok1 := findPane(tui.lastLayout, 1)
	r2, ok2 := findPane(tui.lastLayout, 2)
	if !ok1 || !ok2 {
		t.Fatalf("expected panes for gen 1 and gen 2, layout=%+v", tui.lastLayout)
	}
	conText := paneText(rows, conRect)
	p1 := paneText(rows, r1)
	p2 := paneText(rows, r2)
	if !strings.Contains(conText, "gen 1 loaded: fake/printer") || !strings.Contains(conText, "started gen 2: fake/echo") {
		t.Errorf("console pane missing management output:\n%s", conText)
	}
	if !strings.Contains(p1, "printer-line-1") || strings.Contains(p1, "echo:") {
		t.Errorf("gen 1 pane content wrong:\n%s", p1)
	}
	if strings.Contains(p2, "printer-line") || strings.Contains(conText, "printer-line-1") {
		t.Errorf("module output leaked: console:\n%s\ngen2:\n%s", conText, p2)
	}

	// ---- mouse: click the gen 2 pane to focus it, then type into it ----
	cx, cy := (r2.x0+r2.x1)/2, (r2.y0+r2.y1)/2
	term.click(cx, cy)
	waitFor(t, "focus gen 2 after click", func() bool {
		rows := initFrame(t, tui, term)
		return strings.Contains(framePlainText(rows), "typing ▸ gen 2")
	})
	term.typeText("hello\n")
	waitFor(t, "echo module output in its pane", func() bool {
		rows := initFrame(t, tui, term)
		return strings.Contains(paneText(rows, r2), "echo:hello")
	})
	rows = initFrame(t, tui, term)
	p2 = paneText(rows, r2)
	p1 = paneText(rows, r1)
	conText = paneText(rows, conRect)
	if strings.Contains(conText, "echo:hello") || strings.Contains(p1, "echo:hello") {
		t.Errorf("echo output leaked into another pane:\nconsole:\n%s\ngen1:\n%s", conText, p1)
	}
	if strings.Contains(p2, "printer-line") {
		t.Errorf("gen 2 pane contains gen 1 output:\n%s", p2)
	}
	// The focused module's title marks typing; the console's does not.
	if !strings.Contains(p2, "typing") || strings.Contains(conText, "• typing") {
		t.Errorf("focus marker wrong: gen2=%q console=%q", p2, conText)
	}

	// ---- mouse: click the gen 1 tab, then click the console pane ----
	tab1, ok := findTab(tui.lastLayout, 1)
	if !ok {
		t.Fatalf("no tab for gen 1")
	}
	term.click(tab1.x0+1, tui.lastLayout.tabY)
	waitFor(t, "focus gen 1 after tab click", func() bool {
		rows := initFrame(t, tui, term)
		return strings.Contains(framePlainText(rows), "typing ▸ gen 1")
	})
	term.click(conRect.x0+2, conRect.y0+2)
	waitFor(t, "focus console after pane click", func() bool {
		rows := initFrame(t, tui, term)
		ft := framePlainText(rows)
		return strings.Contains(ft, "Enter run") && !strings.Contains(ft, "typing ▸ gen")
	})
	// The console tab also focuses the console.
	tab0, ok := findTab(tui.lastLayout, 0)
	if !ok {
		t.Fatalf("no console tab")
	}
	term.click(tab1.x0+1, tui.lastLayout.tabY)
	waitFor(t, "focus gen 1 again", func() bool {
		return tui.focus() == 1
	})
	term.click(tab0.x0+1, tui.lastLayout.tabY)
	waitFor(t, "focus console via tab 0", func() bool {
		return tui.focus() == 0
	})

	// ---- console command typed into the console pane ----
	term.typeText("list\n")
	select {
	case line := <-tui.cmdCh:
		if line != "list" {
			t.Fatalf("console submitted %q, want %q", line, "list")
		}
		if err := m.exec(line); err != nil {
			t.Fatalf("exec list: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("console did not submit the typed command")
	}
	waitFor(t, "list output in console pane", func() bool {
		rows := initFrame(t, tui, term)
		return strings.Contains(paneText(rows, conRect), "fake/echo")
	})
	rows = initFrame(t, tui, term)
	if !strings.Contains(paneText(rows, conRect), "❯ list") {
		t.Errorf("console pane did not echo the submitted command:\n%s", paneText(rows, conRect))
	}

	// ---- the `focus` management command still works ----
	term.typeText("focus 1\n")
	select {
	case line := <-tui.cmdCh:
		if line != "focus 1" {
			t.Fatalf("console submitted %q, want %q", line, "focus 1")
		}
		if err := m.exec(line); err != nil {
			t.Fatalf("exec focus 1: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("console did not submit focus 1")
	}
	waitFor(t, "focus gen 1 via focus command", func() bool {
		return tui.focus() == 1
	})
	tui.setFocus(0)
	tui.Render()

	// ---- line editing: cursor movement, insert, then run ----
	term.typeText("echo ab")
	term.key(keyLeft) // cursor before 'b'
	term.typeText("X")
	term.typeText("\n")
	select {
	case line := <-tui.cmdCh:
		if line != "echo aXb" {
			t.Fatalf("edited command = %q, want %q", line, "echo aXb")
		}
		if err := m.exec(line); err != nil {
			t.Fatalf("exec echo: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("console did not submit the edited command")
	}
	waitFor(t, "echo output in console", func() bool {
		rows := initFrame(t, tui, term)
		return strings.Contains(paneText(rows, conRect), "aXb")
	})

	// ---- history: Up recalls the last command, Down clears it ----
	term.key(keyUp)
	tui.Render()
	if got := string(tui.input); got != "echo aXb" {
		t.Errorf("history Up gave input %q, want %q", got, "echo aXb")
	}
	term.key(keyDown)
	tui.Render()
	if got := string(tui.input); got != "" {
		t.Errorf("history Down left input %q, want empty", got)
	}

	// ---- keyboard: Tab / Shift+Tab cycle focus console -> gen1 -> gen2 -> console ----
	if f := tui.focus(); f != 0 {
		tui.setFocus(0)
	}
	var gotFocus []uint64
	gotFocus = append(gotFocus, tui.focus())
	for i := 0; i < 3; i++ {
		tui.handleEvent(Event{Kind: EvKey, Key: []byte(keyTab)})
		gotFocus = append(gotFocus, tui.focus())
	}
	if len(gotFocus) != 4 || gotFocus[0] != 0 || gotFocus[1] != 1 || gotFocus[2] != 2 || gotFocus[3] != 0 {
		t.Errorf("Tab focus cycle = %v, want [0 1 2 0]", gotFocus)
	}
	tui.handleEvent(Event{Kind: EvKey, Key: []byte(keyShiftTab)})
	if f := tui.focus(); f != 2 {
		t.Errorf("Shift+Tab focus = %d, want 2", f)
	}
}

// TestFullScreenConsoleScrollAndResize checks wheel/PageUp scrolling of module
// output, the scroll indicator, and resize handling (including the stacked
// narrow layout).
func TestFullScreenConsoleScrollAndResize(t *testing.T) {
	_, m, term, tui := newTUITest(t, 110, 32)
	if err := m.exec("load chatty"); err != nil {
		t.Fatal(err)
	}
	if err := m.exec("run 1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "chatty output tail in pane", func() bool {
		rows := initFrame(t, tui, term)
		r, ok := findPane(tui.lastLayout, 1)
		return ok && strings.Contains(paneText(rows, r), "chatty-line-39")
	})
	rows := initFrame(t, tui, term)
	r, _ := findPane(tui.lastLayout, 1)
	if strings.Contains(paneText(rows, r), "chatty-line-00") {
		t.Errorf("pane shows the first line without scrolling:\n%s", paneText(rows, r))
	}
	cx, cy := (r.x0+r.x1)/2, (r.y0+r.y1)/2
	for i := 0; i < 20; i++ {
		term.wheel(cx, cy, true)
	}
	waitFor(t, "scrolled-up pane shows first line", func() bool {
		rows := initFrame(t, tui, term)
		return strings.Contains(paneText(rows, r), "chatty-line-00")
	})
	rows = initFrame(t, tui, term)
	if !strings.Contains(paneText(rows, r), "▴") {
		t.Errorf("scrolled pane lacks the ▲ scroll indicator:\n%s", paneText(rows, r))
	}
	for i := 0; i < 30; i++ {
		term.wheel(cx, cy, false)
	}
	waitFor(t, "scrolled back to tail", func() bool {
		rows := initFrame(t, tui, term)
		return strings.Contains(paneText(rows, r), "chatty-line-39") && !strings.Contains(paneText(rows, r), "▴")
	})

	// ---- resize: smaller terminal -> fewer rows, layout recomputed ----
	term.resize(92, 22)
	waitFor(t, "frame rows follow resize", func() bool {
		rows := initFrame(t, tui, term)
		return len(rows) == 22 && tui.lastLayout.cols == 92
	})
	// ---- narrow terminal -> stacked layout (console above modules) ----
	term.resize(70, 24)
	waitFor(t, "stacked layout on narrow terminal", func() bool {
		initFrame(t, tui, term)
		l := tui.lastLayout
		return l.cols == 70 && len(l.modules) == 1 && l.console.y1 < l.modules[0].r.y0
	})
	rows = initFrame(t, tui, term)
	plain := framePlainText(rows)
	if !strings.Contains(plain, "chatty-line-39") || !strings.Contains(plain, "0 console") {
		t.Errorf("narrow frame missing content:\n%s", plain)
	}
}

// TestFullScreenConsoleWelcome checks the empty-state welcome card and that a
// module loaded through the console gets its own pane.
func TestFullScreenConsoleWelcome(t *testing.T) {
	_, m, term, tui := newTUITest(t, 110, 32)
	rows := initFrame(t, tui, term)
	plain := framePlainText(rows)
	for _, want := range []string{"welcome", "Vino is not an OS!", "QUICK START", "load", "start 1", "click a pane", "0 console"} {
		if !strings.Contains(plain, want) {
			t.Errorf("welcome frame missing %q:\n%s", want, plain)
		}
	}
	// Type `load printer` into the console (focused by default) and run it.
	term.typeText("load printer\n")
	select {
	case line := <-tui.cmdCh:
		if err := m.exec(line); err != nil {
			t.Fatalf("exec %q: %v", line, err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("console did not submit the load command")
	}
	waitFor(t, "module pane appears after load", func() bool {
		rows := initFrame(t, tui, term)
		_, ok := findPane(tui.lastLayout, 1)
		return ok && strings.Contains(framePlainText(rows), "1 fake/printer")
	})
	plain = framePlainText(initFrame(t, tui, term))
	if strings.Contains(plain, "QUICK START") {
		t.Errorf("welcome card still visible after a module was loaded")
	}
}

// TestFullScreenConsoleQuitCommand drives runInteractive end to end with a
// fake terminal: startup images are loaded/started before the command loop, a
// module's output reaches its pane, management commands typed on the console
// run, and `quit` makes the host exit while nothing was ever written to raw
// stdout (the renderer owns it).
func TestFullScreenConsoleQuitCommand(t *testing.T) {
	h := setupTestHost(t)
	term := newFakeTerm(110, 32)
	lastTerm = term
	var lineBuf bytes.Buffer
	m := newManager(h)
	m.lineWriter = &lineBuf
	setActiveManager(m)
	done := make(chan error, 1)
	go func() {
		done <- m.runInteractive(term, func() error {
			cg, err := m.loadGen("printer", true)
			if err != nil {
				return err
			}
			_, err = m.startModule(cg)
			return err
		})
	}()
	waitFor(t, "startup module output rendered", func() bool {
		return strings.Contains(term.text(), "printer-line-1")
	})
	waitFor(t, "console prompt rendered", func() bool {
		return strings.Contains(stripANSI(term.text()), "❯")
	})
	term.typeText("list\n")
	waitFor(t, "list output rendered", func() bool {
		return strings.Contains(stripANSI(term.text()), "fake/printer")
	})
	term.typeText("quit\n")
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runInteractive: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("runInteractive did not exit after quit command")
	}
	close(term.events)
	if lineBuf.Len() != 0 {
		t.Errorf("full-screen console wrote to raw stdout: %q", lineBuf.String())
	}
}
