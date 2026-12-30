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
	"path/filepath"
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
	held  map[string]bool
	next  uintptr
}

func (h *fakeHost) Load(path string) (string, uintptr, any, error) {
	if strings.Contains(path, "broken") {
		return "", 0, nil, fmt.Errorf("open %s: The system cannot find the file specified", path)
	}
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
	case "fake/long":
		fmt.Println("LONGSTART:" + strings.Repeat("0123456789", 20) + ":LONGEND")
		return 0
	case "fake/cjk":
		fmt.Println("CJKSTART" + strings.Repeat("汉字测试", 12) + "CJKEND")
		fmt.Println("mixed ascii 与 中文 mixed end")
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

// Deps reports no dependencies: the fake host loads standalone single modules.
func (h *fakeHost) Deps(token any) []string { return nil }

// Dependents reports no dependent modules for the same reason.
func (h *fakeHost) Dependents(token any) []string { return nil }

func (h *fakeHost) Unload(token any) error {
	name, _ := token.(string)
	h.mu.Lock()
	held := h.held[name]
	h.mu.Unlock()
	if held {
		return fmt.Errorf("module still has references (goroutine, heap, or globals)")
	}
	return nil
}

func (h *fakeHost) Hold(addr uintptr) {
	h.mu.Lock()
	if h.held == nil {
		h.held = map[string]bool{}
	}
	h.held[h.names[addr]] = true
	h.mu.Unlock()
}

func (h *fakeHost) Drop(addr uintptr) {
	h.mu.Lock()
	delete(h.held, h.names[addr])
	h.mu.Unlock()
}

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

func (f *fakeTerm) press(x, y int) {
	f.send(Event{Kind: EvMouse, Mouse: MouseEvent{Action: MousePress, Button: 0, X: x, Y: y}})
}

func (f *fakeTerm) drag(x, y int) {
	f.send(Event{Kind: EvMouse, Mouse: MouseEvent{Action: MouseDrag, Button: 0, X: x, Y: y}})
}

func (f *fakeTerm) release(x, y int) {
	f.send(Event{Kind: EvMouse, Mouse: MouseEvent{Action: MouseRelease, Button: 0, X: x, Y: y}})
}

func (f *fakeTerm) dblclick(x, y int) {
	f.press(x, y)
	f.release(x, y)
	f.press(x, y)
	f.release(x, y)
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
	deadline := time.Now().Add(20 * time.Second)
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
	setStdioCaptureHost(false)
	t.Cleanup(func() {
		tuiColors = oldColors
		setStdioCaptureHost(true)
	})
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

// flattenPane removes wrapping/padding so assertions can match text that was
// soft-wrapped across rows.
func flattenPane(txt string) string {
	r := strings.NewReplacer("\n", "", " ", "", "\u2502", "", "\u256d", "", "\u256e", "", "\u2570", "", "\u256f", "", "\u2500", "")
	return r.Replace(txt)
}

// checkFrameGeometry asserts every row has exactly cols cells and every pane's
// vertical borders sit in the expected columns.
func checkFrameGeometry(t *testing.T, rows []string, cols int, l layout) {
	t.Helper()
	if len(rows) != l.rows {
		t.Errorf("frame has %d rows, want %d", len(rows), l.rows)
	}
	for i, row := range rows {
		if got := textWidth(stripANSI(row)); got != cols {
			t.Errorf("row %d width = %d, want %d: %q", i, got, cols, stripANSI(row))
		}
	}
	checkBorders := func(r rect) {
		for y := r.y0 + 1; y < r.y1; y++ {
			line := []rune(stripANSI(rows[y]))
			if r.x0 < len(line) && line[r.x0] != '\u2502' {
				t.Errorf("row %d: left border of pane at x=%d is %q, want │", y, r.x0, line[r.x0])
			}
			if r.x1 < len(line) && line[r.x1] != '\u2502' {
				t.Errorf("row %d: right border of pane at x=%d is %q, want │", y, r.x1, line[r.x1])
			}
		}
	}
	if l.console.w() > 0 {
		checkBorders(l.console)
	}
	for _, mg := range l.modules {
		checkBorders(mg.r)
	}
}

// TestFullScreenConsoleMultiplexer drives the full-screen console directly
// (Render + injected events): colored panels, click a pane/tab to focus, keys
// go only to the focused module's stdin, console commands run, keyboard Tab
// cycling, cursor editing and history.
func TestFullScreenConsoleMultiplexer(t *testing.T) {
	// 140 columns: the full header (brand + focus pill + "native module host" +
	// runtime.Version()) must fit beside the stats; go1.26.0-X:jsonv2 is longer
	// than go1.27.5 and at 120 columns the header legitimately falls back to the
	// short form (covered by TestFullScreenConsoleLayoutSweep).
	_, m, term, tui := newTUITest(t, 140, 32)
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
	for _, want := range []string{"Vino", "native module host", "keyboard ▸ console", "0 console", "1 fake/printer", "2 fake/echo"} {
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
	waitFor(t, "history Up recalls the last command", func() bool {
		tui.Render()
		return string(tui.input) == "echo aXb"
	})
	term.key(keyDown)
	waitFor(t, "history Down clears the input", func() bool {
		tui.Render()
		return string(tui.input) == ""
	})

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
	for _, want := range []string{"welcome", "Vino is not an OS!", "Vino 不是操作系统！", "原生模块宿主",
		"QUICK START", "快速上手", "load", "start 1", "click a pane", "0 console"} {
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
	setStdioCaptureHost(false)
	t.Cleanup(func() { setStdioCaptureHost(true) })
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

// TestFullScreenConsoleSoftWrap checks that long lines in both the console pane
// and a module pane wrap instead of being cut off at the pane edge.
func TestFullScreenConsoleSoftWrap(t *testing.T) {
	_, m, term, tui := newTUITest(t, 100, 32)
	// Console pane: a long `echo` line (wider than the console pane) wraps so
	// both its head and its tail are visible.
	long := "WRAPSTART" + strings.Repeat("z", 80) + "WRAPEND"
	term.typeText("echo " + long + "\n")
	select {
	case line := <-tui.cmdCh:
		if err := m.exec(line); err != nil {
			t.Fatalf("exec echo: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("console did not submit the long echo command")
	}
	waitFor(t, "long console line wrapped (tail visible)", func() bool {
		rows := initFrame(t, tui, term)
		txt := paneText(rows, tui.lastLayout.console)
		return strings.Contains(txt, "WRAPSTART") && strings.Contains(txt, "WRAPEND")
	})
	// Module pane: a 200-char output line wraps so its tail is visible too.
	if err := m.exec("load long"); err != nil {
		t.Fatal(err)
	}
	if err := m.exec("run 1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "long module line wrapped (tail visible)", func() bool {
		rows := initFrame(t, tui, term)
		r, ok := findPane(tui.lastLayout, 1)
		if !ok {
			return false
		}
		txt := paneText(rows, r)
		return strings.Contains(txt, "LONGSTART:") && strings.Contains(txt, ":LONGEND")
	})
	rows := initFrame(t, tui, term)
	r, _ := findPane(tui.lastLayout, 1)
	txt := paneText(rows, r)
	if n := strings.Count(txt, "0123456789"); n < 10 {
		t.Errorf("wrapped module line split into only %d chunks, want >= 10:\n%s", n, txt)
	}
	// Every rendered row still has exactly the terminal width (no overflow).
	for i, row := range rows {
		if got := textWidth(stripANSI(row)); got != 100 {
			t.Errorf("row %d has width %d, want 100: %q", i, got, stripANSI(row))
		}
	}
}

// TestFullScreenConsoleDragResize checks dragging the console|modules divider,
// a divider between two module panes, and the stacked-layout divider.
func TestFullScreenConsoleDragResize(t *testing.T) {
	_, m, term, tui := newTUITest(t, 110, 32)
	for _, cmd := range []string{"load printer", "load echo", "start 1", "start 2"} {
		if err := m.exec(cmd); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
	}
	waitFor(t, "module panes ready", func() bool {
		initFrame(t, tui, term)
		return len(tui.lastLayout.modules) == 2
	})
	initFrame(t, tui, term)
	l := tui.lastLayout
	w0 := l.console.w()
	vd := l.vDivX
	if vd <= 0 {
		t.Fatalf("no vertical divider in split layout: %+v", l)
	}
	// Drag the console|modules divider 8 cells to the right.
	term.press(vd, l.rows/2)
	term.drag(vd+4, l.rows/2)
	term.drag(vd+8, l.rows/2)
	term.release(vd+8, l.rows/2)
	waitFor(t, "console pane widened by divider drag", func() bool {
		initFrame(t, tui, term)
		return tui.lastLayout.console.w() >= w0+6
	})
	// Drag the divider between gen 1 and gen 2 down by 2 rows.
	initFrame(t, tui, term)
	l = tui.lastLayout
	if len(l.modDivs) != 1 {
		t.Fatalf("expected one module divider, got %v", l.modDivs)
	}
	h0, h1 := l.modules[0].r.h(), l.modules[1].r.h()
	bx, by := l.modules[0].r.x0+4, l.modDivs[0]
	term.press(bx, by)
	term.drag(bx, by+1)
	term.drag(bx, by+2)
	term.release(bx, by+2)
	waitFor(t, "module panes resized by divider drag", func() bool {
		initFrame(t, tui, term)
		mm := tui.lastLayout.modules
		if len(mm) != 2 {
			return false
		}
		return mm[0].r.h() >= h0+1 && mm[1].r.h() <= h1-1
	})
	// Stacked layout: drag the console|modules divider down by 2 rows.
	term.resize(70, 24)
	waitFor(t, "stacked layout active", func() bool {
		initFrame(t, tui, term)
		l := tui.lastLayout
		return l.cols == 70 && l.hDivTop >= 0 && len(l.modules) == 2
	})
	initFrame(t, tui, term)
	l = tui.lastLayout
	c0 := l.console.h()
	term.press(5, l.hDivTop)
	term.drag(5, l.hDivTop+2)
	term.release(5, l.hDivTop+2)
	waitFor(t, "stacked console pane resized by divider drag", func() bool {
		initFrame(t, tui, term)
		return tui.lastLayout.console.h() >= c0+1
	})
}

// TestFullScreenConsoleZoom checks double-click zoom: a pane fills the body,
// keys keep going to the right place, Esc restores the split layout, and
// clicking another tab leaves zoom and focuses that pane.
func TestFullScreenConsoleZoom(t *testing.T) {
	_, m, term, tui := newTUITest(t, 110, 32)
	for _, cmd := range []string{"load printer", "load echo", "start 1", "start 2"} {
		if err := m.exec(cmd); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
	}
	waitFor(t, "gen 2 pane ready", func() bool {
		rows := initFrame(t, tui, term)
		r, ok := findPane(tui.lastLayout, 2)
		return ok && strings.Contains(paneText(rows, r), "no output yet")
	})
	initFrame(t, tui, term)
	r2, _ := findPane(tui.lastLayout, 2)
	// Double-click the gen 2 pane -> zoom; keys now go to gen 2's stdin.
	term.dblclick((r2.x0+r2.x1)/2, (r2.y0+r2.y1)/2)
	waitFor(t, "gen 2 pane zoomed to full body", func() bool {
		rows := initFrame(t, tui, term)
		l := tui.lastLayout
		if len(l.modules) != 1 || l.modules[0].gen != 2 {
			return false
		}
		return l.modules[0].r.w() == 110 && strings.Contains(paneText(rows, l.modules[0].r), "typing")
	})
	term.typeText("hi\n")
	waitFor(t, "zoomed gen 2 echoes input", func() bool {
		rows := initFrame(t, tui, term)
		return strings.Contains(paneText(rows, tui.lastLayout.modules[0].r), "echo:hi")
	})
	// Esc restores the split layout.
	term.key(keyEsc)
	waitFor(t, "Esc restores split layout", func() bool {
		initFrame(t, tui, term)
		l := tui.lastLayout
		return len(l.modules) == 2 && l.console.w() > 0
	})
	// Double-click the console tab: zoom the console, then click the gen 1 tab
	// to leave zoom and focus gen 1.
	initFrame(t, tui, term)
	tab0, ok := findTab(tui.lastLayout, 0)
	if !ok {
		t.Fatal("no console tab")
	}
	term.dblclick(tab0.x0+1, tui.lastLayout.tabY)
	waitFor(t, "console pane zoomed", func() bool {
		rows := initFrame(t, tui, term)
		l := tui.lastLayout
		return len(l.modules) == 0 && l.console.w() == 110 && strings.Contains(paneText(rows, l.console), "console")
	})
	tab1, ok := findTab(tui.lastLayout, 1)
	if !ok {
		t.Fatal("no gen 1 tab while zoomed")
	}
	term.click(tab1.x0+1, tui.lastLayout.tabY)
	waitFor(t, "tab click leaves zoom and focuses gen 1", func() bool {
		initFrame(t, tui, term)
		l := tui.lastLayout
		return len(l.modules) == 2 && tui.focus() == 1
	})
}

// TestConsoleHelp checks `help`, `help <command>` and unknown topics: the guide
// must carry real usage instructions, not just a list of names.
func TestConsoleHelp(t *testing.T) {
	_, m, term, tui := newTUITest(t, 110, 32)
	initFrame(t, tui, term)
	// Run `help` through the console pane (typed + Enter).
	term.typeText("help\n")
	select {
	case line := <-tui.cmdCh:
		if line != "help" {
			t.Fatalf("submitted %q, want help", line)
		}
		if err := m.exec(line); err != nil {
			t.Fatalf("exec help: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("console did not submit help")
	}
	// The overview ends with the demo-script/topic lines; scroll up to reach the top.
	// Long lines are soft-wrapped, so compare on a flattened view of the pane text
	// (box borders / padding / newlines removed).
	flat := func(txt string) string {
		r := strings.NewReplacer("\n", "", " ", "", "│", "", "╭", "", "╮", "", "╰", "", "╯", "", "─", "")
		return r.Replace(txt)
	}
	waitFor(t, "help overview tail in console", func() bool {
		rows := initFrame(t, tui, term)
		txt := flat(paneText(rows, tui.lastLayout.console))
		return strings.Contains(txt, "module-ctl-demo.txt") && strings.Contains(txt, "module-ctl-output-demo.txt")
	})
	conRect := tui.lastLayout.console
	for i := 0; i < 160; i++ {
		term.wheel((conRect.x0+conRect.x1)/2, (conRect.y0+conRect.y1)/2, true)
	}
	waitFor(t, "help overview top in console", func() bool {
		rows := initFrame(t, tui, term)
		txt := flat(paneText(rows, tui.lastLayout.console))
		return strings.Contains(txt, "quickguide") && strings.Contains(txt, "Screen") && strings.Contains(txt, "Badges")
	})
	// `help input`: a detailed page with usage, description and example.
	term.typeText("help input\n")
	select {
	case line := <-tui.cmdCh:
		if line != "help input" {
			t.Fatalf("submitted %q, want help input", line)
		}
		if err := m.exec(line); err != nil {
			t.Fatalf("exec help input: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("console did not submit help input")
	}
	waitFor(t, "help input page in console", func() bool {
		rows := initFrame(t, tui, term)
		txt := flat(paneText(rows, tui.lastLayout.console))
		return strings.Contains(txt, "usage:") && strings.Contains(txt, "example:") && strings.Contains(txt, "stdin")
	})
	// Unknown topic is an error that lists the available topics.
	err := m.exec("help nosuchtopic")
	if err == nil || !strings.Contains(err.Error(), "unknown help topic") || !strings.Contains(err.Error(), "input") {
		t.Errorf("help unknown topic error = %v, want unknown-topic error listing topics", err)
	}
	// Every command in the overview has a detailed page, in English and Chinese.
	for _, cmd := range []string{"load", "update", "activate", "rollback", "start", "run", "wait", "input", "eof",
		"list", "status", "acquire", "drain", "retire", "hold", "unload", "route", "call", "focus", "clear", "echo", "sleep", "quit", "help",
		"keys", "mouse", "layout", "io", "modules", "routes", "refs", "copy", "complete", "faults", "generations"} {
		if _, ok := helpPages[cmd]; !ok {
			t.Errorf("help page missing for %q", cmd)
		}
		if _, ok := helpPagesZH[cmd]; !ok {
			t.Errorf("Chinese help page missing for %q", cmd)
		}
	}
	// Bilingual help: the overview prints the English guide first and the
	// Chinese guide after it; every detailed page prints the Chinese half first
	// and the English half after it. The raw console log keeps the full text.
	tui.mu.Lock()
	raw := strings.Join(tui.console, "\n")
	tui.mu.Unlock()
	enIdx := strings.Index(raw, "Vino / MyOS module console - quick guide")
	zhIdx := strings.Index(raw, "Vino / MyOS 模块控制台 - 快速指南")
	if enIdx < 0 || zhIdx < 0 || enIdx > zhIdx {
		t.Errorf("help overview is not bilingual in the expected order (en=%d zh=%d)", enIdx, zhIdx)
	}
	for _, want := range []string{"▸ 屏幕", "▸ 鼠标", "▸ 复制 / 粘贴", "▸ 键盘", "▸ 命令", "▸ 专题"} {
		if !strings.Contains(raw, want) {
			t.Errorf("Chinese help overview missing section %q", want)
		}
	}
	// `help input` printed the Chinese page first, then the English page.
	zhInput := strings.Index(raw, "input - 给模块 stdin 发送一行文本")
	enInput := strings.Index(raw, "input - send one line to a module's stdin")
	if zhInput < 0 || enInput < 0 || zhInput > enInput {
		t.Errorf("help input is not bilingual in the expected order (zh=%d en=%d)", zhInput, enInput)
	}
	if !strings.Contains(raw, "用法 / usage:   input <generation-id> <text...>") {
		t.Errorf("Chinese help input page missing its usage line")
	}
}

// TestFullScreenConsoleCommandsAndEcho types a sequence of management commands
// into the console pane and checks that each submitted command is echoed in the
// log exactly as typed, in order, followed by its result - never a different or
// stale command.
func TestFullScreenConsoleCommandsAndEcho(t *testing.T) {
	_, m, term, tui := newTUITest(t, 110, 32)
	initFrame(t, tui, term)
	type step struct {
		cmd  string
		want string
	}
	steps := []step{
		{"echo one-e2e", "one-e2e"},
		{"load printer", "gen 1 loaded: fake/printer"},
		{"start 1", "started gen 1: fake/printer"},
		{"wait 1", "wait gen 1: fake/printer() = 7"},
		{"list", "1   fake/printer"},
		{"help route", "usage:   route"},
	}
	for _, st := range steps {
		if st.cmd == "wait 1" {
			// `wait` in the full-screen console never blocks: wait until the
			// started run has finished, then `wait 1` reports its result.
			// The finish line is printed and run.done closed only after
			// running is cleared and last is set, so wait for done itself:
			// checking running==nil/last!=nil alone can race with the finish
			// output on a slow runner and make `wait 1` report "still running".
			waitFor(t, "gen 1 run finished before wait", func() bool {
				cg, err := m.gen(1)
				if err != nil {
					return false
				}
				m.mu.Lock()
				run := cg.last
				m.mu.Unlock()
				if run == nil {
					return false
				}
				select {
				case <-run.done:
					return true
				default:
					return false
				}
			})
		}
		term.typeText(st.cmd + "\n")
		select {
		case line := <-tui.cmdCh:
			if line != st.cmd {
				t.Fatalf("console submitted %q, want %q", line, st.cmd)
			}
			if err := m.exec(line); err != nil {
				t.Fatalf("exec %q: %v", line, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("console did not submit %q", st.cmd)
		}
		waitFor(t, "result of "+st.cmd, func() bool {
			rows := initFrame(t, tui, term)
			return strings.Contains(flattenPane(paneText(rows, tui.lastLayout.console)), strings.ReplaceAll(st.want, " ", ""))
		})
	}
	// The console log must contain the echoed commands in the submitted order,
	// exactly as typed (never a different or reordered command).
	tui.mu.Lock()
	logLines := append([]string(nil), tui.console...)
	tui.mu.Unlock()
	joined := strings.Join(logLines, "\n")
	flatLog := strings.NewReplacer(" ", "").Replace(joined)
	idx := 0
	for _, st := range steps {
		needle := "❯" + strings.ReplaceAll(st.cmd, " ", "")
		k := strings.Index(flatLog[idx:], needle)
		if k < 0 {
			t.Fatalf("console log missing echo of %q after index %d; full log:\n%s", st.cmd, idx, joined)
		}
		idx += k + len(needle)
	}
	// The command line is empty again after each submit.
	if got := string(tui.input); got != "" {
		t.Errorf("input after submits = %q, want empty", got)
	}
}

// TestFullScreenConsoleKeyboardAndEOF drives the TUI with the keyboard only:
// Tab switches panes, keys in a module pane reach only that module's stdin, and
// Ctrl+D closes its stdin so the module reads EOF and finishes.
func TestFullScreenConsoleKeyboardAndEOF(t *testing.T) {
	_, m, term, tui := newTUITest(t, 110, 32)
	for _, cmd := range []string{"load printer", "load echo", "start 2"} {
		if err := m.exec(cmd); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
	}
	initFrame(t, tui, term)
	if f := tui.focus(); f != 0 {
		t.Fatalf("initial focus = %d, want console", f)
	}
	// Tab -> gen 1 -> gen 2 (echo).
	tui.handleEvent(Event{Kind: EvKey, Key: []byte(keyTab)})
	tui.handleEvent(Event{Kind: EvKey, Key: []byte(keyTab)})
	if f := tui.focus(); f != 2 {
		t.Fatalf("focus after 2x Tab = %d, want 2", f)
	}
	waitFor(t, "gen 2 focused", func() bool {
		rows := initFrame(t, tui, term)
		return strings.Contains(framePlainText(rows), "keyboard ▸ gen 2 fake/echo")
	})
	// A literal Tab while a module pane is focused switches panes instead of
	// reaching the module: type "a", Tab, "b" -> only "a" reaches gen 2.
	term.typeText("a")
	term.key(keyTab) // -> console (focus leaves gen 2)
	waitFor(t, "Tab left gen 2 for console", func() bool {
		initFrame(t, tui, term)
		return tui.focus() == 0
	})
	term.key(keyShiftTab) // -> back to gen 2
	waitFor(t, "Shift+Tab back to gen 2", func() bool {
		initFrame(t, tui, term)
		return tui.focus() == 2
	})
	term.typeText("b\n")
	waitFor(t, "gen 2 echoes the typed line", func() bool {
		rows := initFrame(t, tui, term)
		r, ok := findPane(tui.lastLayout, 2)
		if !ok {
			return false
		}
		txt := paneText(rows, r)
		return strings.Contains(txt, "echo:ab") && !strings.Contains(txt, "echo:b")
	})
	// Console pane must not contain the module's echo output.
	rows := initFrame(t, tui, term)
	conTxt := paneText(rows, tui.lastLayout.console)
	for _, bad := range []string{"echo:ab", "printer-line"} {
		if strings.Contains(conTxt, bad) {
			t.Errorf("console pane contains module output %q:\n%s", bad, conTxt)
		}
	}
	// Ctrl+D in the module pane closes its stdin -> module reads EOF, returns 42.
	term.key("\x04")
	waitFor(t, "gen 2 finished after Ctrl+D EOF", func() bool {
		rows := initFrame(t, tui, term)
		r, ok := findPane(tui.lastLayout, 2)
		if !ok {
			return false
		}
		return strings.Contains(paneText(rows, r), "exited 42") && strings.Contains(framePlainText(rows), "✔ 1 exited")
	})
	// Typing more keys after the module exited does not resurrect it.
	term.typeText("zzz\n")
	time.Sleep(50 * time.Millisecond)
	rows = initFrame(t, tui, term)
	if txt := paneText(rows, func() rect { r, _ := findPane(tui.lastLayout, 2); return r }()); strings.Contains(txt, "echo:zzz") {
		t.Errorf("exited module still echoed input:\n%s", txt)
	}
}

// TestFullScreenConsoleLayoutSweep renders a populated state at many terminal
// sizes: no panic, every row is exactly cols cells, and pane borders stay in
// their columns (including the stacked narrow layout).
func TestFullScreenConsoleLayoutSweep(t *testing.T) {
	_, m, term, tui := newTUITest(t, 110, 32)
	for _, cmd := range []string{"load printer", "load echo", "load chatty", "load long", "load cjk", "start 3", "start 4", "start 5"} {
		if err := m.exec(cmd); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
	}
	for i := 0; i < 30; i++ {
		term.typeText("echo sweep-" + strings.Repeat("x", 20) + "\n")
		select {
		case line := <-tui.cmdCh:
			if err := m.exec(line); err != nil {
				t.Fatalf("exec: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("console did not submit sweep echo")
		}
	}
	for _, cols := range []int{40, 55, 70, 87, 88, 99, 110, 130, 160} {
		for _, rows := range []int{12, 14, 18, 24, 32, 44} {
			term.mu.Lock()
			term.cols, term.rows = cols, rows
			term.mu.Unlock()
			term.send(Event{Kind: EvResize})
			waitFor(t, "resize applied", func() bool {
				initFrame(t, tui, term)
				return tui.lastLayout.cols == cols && tui.lastLayout.rows == rows
			})
			gotRows := initFrame(t, tui, term)
			checkFrameGeometry(t, gotRows, cols, tui.lastLayout)
			// The top row always carries the brand and the focus pill.
			top := stripANSI(gotRows[0])
			if !strings.Contains(top, "Vino") || !strings.Contains(top, "keyboard") {
				t.Errorf("%dx%d: header missing brand/focus: %q", cols, rows, top)
			}
		}
	}
}

// TestFullScreenConsoleHiddenModules checks that when there are more modules
// than fit, a "+N more" row is shown and focusing a hidden module via its tab
// brings it into view.
func TestFullScreenConsoleHiddenModules(t *testing.T) {
	_, m, term, tui := newTUITest(t, 110, 16)
	for _, cmd := range []string{"load printer", "load echo", "load chatty", "load long", "load cjk"} {
		if err := m.exec(cmd); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
	}
	initFrame(t, tui, term)
	l := tui.lastLayout
	if len(l.modules) >= 5 {
		t.Fatalf("expected hidden modules at rows=16, got %d visible", len(l.modules))
	}
	plain := framePlainText(initFrame(t, tui, term))
	if !strings.Contains(plain, "more module(s)") {
		t.Errorf("frame missing '+N more' hint:\n%s", plain)
	}
	// Tab to the last module: it must be swapped into the visible pane list.
	tab5, ok := findTab(l, 5)
	if !ok {
		t.Fatalf("no tab for gen 5; tabs=%v", l.tabHits)
	}
	term.click(tab5.x0+1, l.tabY)
	waitFor(t, "hidden gen 5 becomes visible when focused", func() bool {
		initFrame(t, tui, term)
		_, ok := findPane(tui.lastLayout, 5)
		return ok && tui.focus() == 5
	})
}

// TestFullScreenConsoleCJKAndBorders checks wide (CJK) module output wrapping:
// borders stay aligned, the full line (head and tail) is shown, and every row
// keeps the terminal width.
func TestFullScreenConsoleCJKAndBorders(t *testing.T) {
	_, m, term, tui := newTUITest(t, 110, 32)
	for _, cmd := range []string{"load cjk", "run 1"} {
		if err := m.exec(cmd); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
	}
	waitFor(t, "CJK output wrapped in pane", func() bool {
		rows := initFrame(t, tui, term)
		r, ok := findPane(tui.lastLayout, 1)
		if !ok {
			return false
		}
		txt := flattenPane(paneText(rows, r))
		return strings.Contains(txt, "CJKSTART") && strings.Contains(txt, "CJKEND") && strings.Contains(txt, "mixedascii与中文mixedend")
	})
	rows := initFrame(t, tui, term)
	checkFrameGeometry(t, rows, 110, tui.lastLayout)
	// The CJK line must occupy several rows (wide runes count 2 cells).
	r, _ := findPane(tui.lastLayout, 1)
	if txt := paneText(rows, r); !strings.Contains(txt, "汉字测试") {
		t.Errorf("CJK content missing:\n%s", txt)
	}
}

// TestFullScreenConsoleNoColor checks the NO_COLOR path: no 256-color SGR is
// emitted, but the layout, focus pill and text remain readable.
func TestFullScreenConsoleNoColor(t *testing.T) {
	_, m, term, tui := newTUITest(t, 110, 32)
	for _, cmd := range []string{"load printer", "start 1"} {
		if err := m.exec(cmd); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
	}
	waitFor(t, "printer output", func() bool {
		rows := initFrame(t, tui, term)
		r, ok := findPane(tui.lastLayout, 1)
		return ok && strings.Contains(paneText(rows, r), "printer-line-1")
	})
	old := tuiColors
	tuiColors = false
	defer func() { tuiColors = old }()
	tui.Render()
	rows := lastFrame(term.text())
	raw := strings.Join(rows, "\n")
	if strings.Contains(raw, "\x1b[38;5;") || strings.Contains(raw, "\x1b[48;5;") {
		t.Errorf("NO_COLOR path still emitted 256-color SGR in the last frame")
	}
	plain := framePlainText(rows)
	for _, want := range []string{"Vino", "keyboard ▸ console", "0 console", "printer-line-1", "╭", "│"} {
		if !strings.Contains(plain, want) {
			t.Errorf("NO_COLOR frame missing %q:\n%s", want, plain)
		}
	}
	// Focus is still marked with reverse video (or bold) without colors.
	if !strings.Contains(raw, "\x1b[7m") && !strings.Contains(raw, "\x1b[1m") {
		t.Errorf("NO_COLOR frame lost focus emphasis (no reverse/bold SGR)")
	}
}

// typeKeys feeds text to the UI as key events (synchronous, for deterministic
// console editing / completion tests).
func typeKeys(tui *tuiState, text string) {
	for _, r := range text {
		tui.handleEvent(Event{Kind: EvKey, Key: []byte(string(r))})
	}
}

func pressKey(tui *tuiState, key string) {
	tui.handleEvent(Event{Kind: EvKey, Key: []byte(key)})
}

func tuiInput(tui *tuiState) string {
	tui.mu.Lock()
	defer tui.mu.Unlock()
	return string(tui.input)
}

// TestConsoleLoadPathsAndErrors checks bare image names / repo-root-relative
// paths (load works from any directory), Tab-completable image lookup, and
// that a bad image is reported as a console error instead of crashing.
func TestConsoleLoadPathsAndErrors(t *testing.T) {
	root := t.TempDir()
	build := filepath.Join(root, "research", "proto", "build")
	bin := filepath.Join(root, "research", "verify", "bin")
	if err := os.MkdirAll(build, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	img := filepath.Join(build, "demo-one-meta.myx")
	if err := os.WriteFile(img, []byte("dummy"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(bin)
	if got := resolveImagePath("demo-one"); got != img {
		t.Errorf("resolveImagePath(demo-one) = %q, want %q", got, img)
	}
	if got := resolveImagePath("demo-one-meta.myx"); got != img {
		t.Errorf("resolveImagePath(demo-one-meta.myx) = %q, want %q", got, img)
	}
	if got := resolveImagePath("research/proto/build/demo-one-meta.myx"); got != img {
		t.Errorf("resolveImagePath(repo-relative) = %q, want %q", got, img)
	}
	if got := resolveImagePath("does-not-exist"); got != "does-not-exist" {
		t.Errorf("resolveImagePath(missing) = %q, want unchanged", got)
	}

	_, m, term, tui := newTUITest(t, 110, 32)
	// Bare image name: resolved to the file and handed to the host.
	if err := m.exec("load demo-one"); err != nil {
		t.Fatalf("load demo-one: %v", err)
	}
	cg, err := m.gen(1)
	if err != nil {
		t.Fatal(err)
	}
	if cg.path != img {
		t.Errorf("loaded path = %q, want resolved %q", cg.path, img)
	}
	// Repo-root-relative path works from the nested directory too.
	if err := m.exec("load research/proto/build/demo-one-meta.myx"); err != nil {
		t.Fatalf("load repo-relative: %v", err)
	}
	// A host load failure is an error line with an actionable hint.
	err = m.exec("load broken")
	if err == nil {
		t.Fatal("load broken: want error")
	}
	if !strings.Contains(err.Error(), "image not found") || !strings.Contains(err.Error(), "help load") {
		t.Errorf("load error = %v, want image-not-found hint", err)
	}
	// The console command loop prints returned errors as "error: ..." lines
	// (m.exec only returns them); the host lives on.
	m.out("error: %v\n", err)
	waitFor(t, "load error in console", func() bool {
		rows := initFrame(t, tui, term)
		return strings.Contains(framePlainText(rows), "error: cannot load")
	})
	if err := m.exec("load demo-one"); err != nil {
		t.Fatalf("host unusable after failed load: %v", err)
	}
}

// TestConsoleClearCommand checks `clear`/`cls` and Ctrl+L empty the console log
// while leaving the input line, history and module panes intact.
func TestConsoleClearCommand(t *testing.T) {
	_, m, term, tui := newTUITest(t, 110, 32)
	if err := m.exec("echo kept-in-module?"); err != nil {
		t.Fatal(err)
	}
	if err := m.exec("load printer"); err != nil {
		t.Fatal(err)
	}
	if err := m.exec("start 1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "printer output", func() bool {
		rows := initFrame(t, tui, term)
		r, ok := findPane(tui.lastLayout, 1)
		return ok && strings.Contains(paneText(rows, r), "printer-line-1")
	})
	if err := m.exec("clear"); err != nil {
		t.Fatalf("clear: %v", err)
	}
	waitFor(t, "console cleared", func() bool {
		tui.mu.Lock()
		n := len(tui.console)
		tui.mu.Unlock()
		rows := initFrame(t, tui, term)
		con := paneText(rows, tui.lastLayout.console)
		// Only the prompt/notice remain; old lines are gone.
		return n == 0 && !strings.Contains(con, "printer") && !strings.Contains(con, "kept-in-module")
	})
	// Module pane output is untouched by clearing the console.
	rows := initFrame(t, tui, term)
	r, _ := findPane(tui.lastLayout, 1)
	if !strings.Contains(paneText(rows, r), "printer-line-1") {
		t.Errorf("clear removed module pane output:\n%s", paneText(rows, r))
	}
	// Ctrl+L clears again. Submit a command through the input line so it lands
	// in the history.
	typeKeys(tui, "echo temp")
	pressKey(tui, keyEnter)
	select {
	case line := <-tui.cmdCh:
		if err := m.exec(line); err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("echo temp not submitted")
	}
	waitFor(t, "echo temp printed", func() bool {
		rows := initFrame(t, tui, term)
		return strings.Contains(paneText(rows, tui.lastLayout.console), "temp")
	})
	pressKey(tui, "\x0c")
	waitFor(t, "Ctrl+L cleared console", func() bool {
		tui.mu.Lock()
		defer tui.mu.Unlock()
		return len(tui.console) == 0
	})
	// History still recalls previous commands after a clear.
	pressKey(tui, keyUp)
	waitFor(t, "history after clear", func() bool {
		return tuiInput(tui) == "echo temp"
	})
}

// TestConsoleUnloadPolicyAndHints checks the unload semantics and hints:
// a single/current generation can be unloaded directly (auto-retire, default
// route cleared), a running module or a held/ref'd generation is refused with
// an actionable hint, and unrelated modules never block each other.
func TestConsoleUnloadPolicyAndHints(t *testing.T) {
	_, m, term, tui := newTUITest(t, 110, 32)
	for _, cmd := range []string{"load printer", "load echo", "run 1", "start 2"} {
		if err := m.exec(cmd); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
	}
	// `run` is non-blocking in the full-screen console; wait until gen 1's
	// printer run has actually finished before unloading it.
	waitFor(t, "gen 1 run finished", func() bool {
		cg, err := m.gen(1)
		if err != nil {
			return false
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		return cg.running == nil && cg.last != nil
	})
	initFrame(t, tui, term)
	// gen 2 is still running: unload is refused with a hint (needs EOF first).
	err := m.exec("unload 2")
	if err == nil || !strings.Contains(err.Error(), "still has references") || !strings.Contains(err.Error(), "eof 2") {
		t.Errorf("unload running = %v, want running/EOF hint", err)
	}
	// gen 1 is the current default route (and gen 2 is unrelated): unload 1
	// works directly without switching, and clears the default route.
	if err := m.exec("unload 1"); err != nil {
		t.Fatalf("unload current gen 1: %v", err)
	}
	waitFor(t, "gen 1 unmapped directly; default route cleared; gen 2 still running", func() bool {
		rows := initFrame(t, tui, term)
		flat := strings.NewReplacer("\n", "", " ", "", "│", "", "─", "", "╭", "", "╮", "", "╰", "", "╯", "").Replace(framePlainText(rows))
		return strings.Contains(flat, "unloadgen1:ok") && strings.Contains(flat, "defaultroutecleared") &&
			strings.Contains(flat, "fake/echo")
	})
	// gen 1's pane/tab is gone; only gen 2 remains.
	waitFor(t, "gen 1 pane/tab removed after unload", func() bool {
		rows := initFrame(t, tui, term)
		tab := rows[1]
		return !strings.Contains(tab, "1 fake/printer") && strings.Contains(tab, "2 fake/echo")
	})
	// No current generation: run/start without an id explain.
	err = m.exec("run")
	if err == nil || !strings.Contains(err.Error(), "no current generation") || !strings.Contains(err.Error(), "load") {
		t.Errorf("run without current = %v, want no-current hint", err)
	}
	// A second unload reports already unmapped.
	err = m.exec("unload 1")
	if err == nil || !strings.Contains(err.Error(), "already unmapped") {
		t.Errorf("second unload = %v, want already unmapped", err)
	}
	// Retiring an already Retired generation says so.
	err = m.exec("retire 1")
	if err == nil || !strings.Contains(err.Error(), "already retired") || !strings.Contains(err.Error(), "unload") {
		t.Errorf("retire retired = %v, want already-retired hint", err)
	}
	// Named route blocks retire/unload until moved.
	if err := m.exec("load printer"); err != nil {
		t.Fatal(err)
	}
	if err := m.exec("load echo"); err != nil {
		t.Fatal(err)
	}
	if err := m.exec("route set api 3"); err != nil {
		t.Fatal(err)
	}
	err = m.exec("unload 3")
	if err == nil || !strings.Contains(err.Error(), "route") || !strings.Contains(err.Error(), "api") || !strings.Contains(err.Error(), "move the route") {
		t.Errorf("routed unload error = %v, want route hint", err)
	}
	// Moving the route away lets gen 3 retire; a held host reference then
	// refuses the unload with a drop hint (the generation stays Retired).
	if err := m.exec("route set api 4"); err != nil {
		t.Fatal(err)
	}
	if err := m.exec("hold 3"); err != nil {
		t.Fatal(err)
	}
	err = m.exec("unload 3")
	if err == nil || !strings.Contains(err.Error(), "unload refused") || !strings.Contains(err.Error(), "drop 3") {
		t.Errorf("held unload error = %v, want drop hint", err)
	}
	if err := m.exec("drop 3"); err != nil {
		t.Fatal(err)
	}
	if err := m.exec("unload 3"); err != nil {
		t.Fatalf("unload 3 after drop/route move: %v", err)
	}
	// Drain on an Active/routed generation says to retire/unload directly.
	err = m.exec("drain 4")
	if err == nil || !strings.Contains(err.Error(), "retire 4") {
		t.Errorf("drain Active = %v, want retire-directly hint", err)
	}
}

// TestFullScreenConsoleSelectionCopyPaste checks mouse drag selection +
// auto-copy to the clipboard, Ctrl+Insert pane copy, Ctrl+V / paste into the
// console input line and into a module's stdin.
func TestFullScreenConsoleSelectionCopyPaste(t *testing.T) {
	oldRead, oldWrite := clipboardRead, clipboardWrite
	var clip string
	clipboardRead = func() string { return clip }
	clipboardWrite = func(s string) bool { clip = s; return true }
	t.Cleanup(func() { clipboardRead, clipboardWrite = oldRead, oldWrite })

	_, m, term, tui := newTUITest(t, 110, 32)
	for _, cmd := range []string{"load printer", "load echo", "start 1", "start 2"} {
		if err := m.exec(cmd); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
	}
	waitFor(t, "printer output in gen 1", func() bool {
		rows := initFrame(t, tui, term)
		r, ok := findPane(tui.lastLayout, 1)
		return ok && strings.Contains(paneText(rows, r), "printer-line-1")
	})
	initFrame(t, tui, term)
	r1, _ := findPane(tui.lastLayout, 1)

	// Drag-select the first content row of gen 1 (whole row). gen 1 shows the
	// tail of the 40-line printer output (lines ~28..40).
	term.press(r1.x0+1, r1.y0+1)
	term.drag(r1.x0+20, r1.y0+1)
	term.drag(r1.x1-1, r1.y0+1)
	term.release(r1.x1-1, r1.y0+1)
	waitFor(t, "selection copied from gen 1 pane", func() bool {
		initFrame(t, tui, term)
		tui.mu.Lock()
		notice := tui.notice
		tui.mu.Unlock()
		return strings.Contains(clip, "printer-line-") && strings.Contains(notice, "copied")
	})
	tui.mu.Lock()
	sel := tui.sel
	notice := tui.notice
	tui.mu.Unlock()
	if sel == nil || !sel.active {
		t.Errorf("selection not active after drag")
	}
	if !strings.Contains(notice, "copied") {
		t.Errorf("notice = %q, want copied N chars", notice)
	}
	// The selected row is highlighted in the rendered frame.
	raw := strings.Join(initFrame(t, tui, term), "\n")
	if !strings.Contains(raw, bg256(pAccent)) {
		t.Errorf("selection highlight not rendered (no accent background in frame)")
	}
	// Typing clears the selection.
	pressKey(tui, "x")
	waitFor(t, "typing clears selection", func() bool {
		tui.mu.Lock()
		defer tui.mu.Unlock()
		return tui.sel == nil
	})
	pressKey(tui, "\x03") // Ctrl+C clears the input line

	// Ctrl+Insert copies the focused pane's visible text when nothing is selected.
	clip = ""
	tui.mu.Lock()
	tui.lastClickAt = time.Time{} // avoid the click being taken as a double-click zoom
	tui.mu.Unlock()
	term.click(r1.x0+3, r1.y0+1) // focus gen 1
	waitFor(t, "gen 1 focused", func() bool { return tui.focus() == 1 })
	pressKey(tui, keyCopy)
	waitFor(t, "Ctrl+Insert copies pane", func() bool {
		return strings.Contains(clip, "printer-line-1") && strings.Contains(clip, "printer-line-2")
	})

	// Paste into the console: line breaks become spaces; Enter runs the command.
	clip = "echo pasted-from-clipboard\nand-more"
	term.click(20, 10) // console pane
	waitFor(t, "console focused", func() bool { return tui.focus() == 0 })
	pressKey(tui, keyPaste)
	waitFor(t, "pasted into console input", func() bool {
		return tuiInput(tui) == "echo pasted-from-clipboard and-more"
	})
	pressKey(tui, keyEnter)
	select {
	case line := <-tui.cmdCh:
		if line != "echo pasted-from-clipboard and-more" {
			t.Fatalf("submitted %q", line)
		}
		if err := m.exec(line); err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pasted command not submitted")
	}
	waitFor(t, "pasted command result", func() bool {
		rows := initFrame(t, tui, term)
		flat := strings.NewReplacer(" ", "", "│", "", "─", "", "╭", "", "╮", "", "╰", "", "╯", "").Replace(paneText(rows, tui.lastLayout.console))
		return strings.Contains(flat, "pasted-from-clipboardand-more")
	})

	// Paste into a module pane: text goes to that module's stdin, line breaks kept.
	r2, _ := findPane(tui.lastLayout, 2)
	clip = "pasteA\npasteB\n"
	term.click((r2.x0+r2.x1)/2, (r2.y0+r2.y1)/2)
	waitFor(t, "gen 2 focused", func() bool { return tui.focus() == 2 })
	pressKey(tui, keyPaste)
	waitFor(t, "pasted lines reach gen 2 stdin", func() bool {
		rows := initFrame(t, tui, term)
		r, ok := findPane(tui.lastLayout, 2)
		if !ok {
			return false
		}
		txt := paneText(rows, r)
		return strings.Contains(txt, "echo:pasteA") && strings.Contains(txt, "echo:pasteB")
	})
}

// TestFullScreenConsoleCompletion checks Tab completion in the console:
// commands, help topics, image/file paths (bare names and repo-root-relative
// paths from a nested directory) and ambiguous candidate hints.
func TestFullScreenConsoleCompletion(t *testing.T) {
	root := t.TempDir()
	build := filepath.Join(root, "research", "proto", "build")
	bin := filepath.Join(root, "research", "verify", "bin")
	if err := os.MkdirAll(build, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"demo-one-meta.myx", "demo-two-meta.myx"} {
		if err := os.WriteFile(filepath.Join(build, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(build, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(build, "nested", "demo-one-meta.myx"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(bin)

	_, m, term, tui := newTUITest(t, 110, 32)
	initFrame(t, tui, term)

	// Command completion: unique prefix -> command + space.
	typeKeys(tui, "lo")
	pressKey(tui, keyTab)
	if got := tuiInput(tui); got != "load " {
		t.Errorf("completing %q gave %q, want %q", "lo", got, "load ")
	}
	// Ctrl+C clears the line, then help <topic> completion.
	pressKey(tui, "\x03")
	typeKeys(tui, "help un")
	pressKey(tui, keyTab)
	if got := tuiInput(tui); got != "help unload " {
		t.Errorf("help completion gave %q, want %q", got, "help unload ")
	}
	pressKey(tui, "\x03")

	// Ambiguous command: common prefix is filled and candidates are listed.
	typeKeys(tui, "l")
	pressKey(tui, keyTab)
	if got := tuiInput(tui); got != "l" {
		t.Errorf("ambiguous completion changed input to %q, want %q", got, "l")
	}
	waitFor(t, "ambiguous candidates listed", func() bool {
		rows := initFrame(t, tui, term)
		flat := framePlainText(rows)
		return strings.Contains(flat, "•") && strings.Contains(flat, "load") && strings.Contains(flat, "list")
	})
	pressKey(tui, "\x03")

	// Image completion by bare name: ambiguous LCP then unique completion.
	typeKeys(tui, "load demo-")
	pressKey(tui, keyTab)
	if got := tuiInput(tui); got != "load demo-" {
		t.Errorf("ambiguous image completion gave %q, want %q", got, "load demo-")
	}
	waitFor(t, "image candidates listed", func() bool {
		rows := initFrame(t, tui, term)
		flat := framePlainText(rows)
		return strings.Contains(flat, "demo-one-meta.myx") && strings.Contains(flat, "demo-two-meta.myx")
	})
	typeKeys(tui, "o")
	pressKey(tui, keyTab)
	if got := tuiInput(tui); got != "load demo-one-meta.myx " {
		t.Errorf("unique image completion gave %q, want %q", got, "load demo-one-meta.myx ")
	}
	pressKey(tui, "\x03")

	// Repo-root-relative directory completion from a nested cwd: the temp
	// workspace root is one of the search roots, so research/proto/build/nested
	// completes even though the shell cwd is research/verify/bin.
	typeKeys(tui, "load research/proto/build/nes")
	pressKey(tui, keyTab)
	if got := tuiInput(tui); got != "load research/proto/build/nested/" {
		t.Errorf("dir completion gave %q, want %q", got, "load research/proto/build/nested/")
	}
	// Then complete a file inside it.
	typeKeys(tui, "demo-o")
	pressKey(tui, keyTab)
	if got := tuiInput(tui); got != "load research/proto/build/nested/demo-one-meta.myx " {
		t.Errorf("path file completion gave %q, want %q", got, "load research/proto/build/nested/demo-one-meta.myx ")
	}
	// `load ` + Tab without a prefix lists the available images.
	pressKey(tui, "\x03")
	typeKeys(tui, "load ")
	pressKey(tui, keyTab)
	waitFor(t, "bare load Tab lists images", func() bool {
		rows := initFrame(t, tui, term)
		flat := framePlainText(rows)
		return strings.Contains(flat, "demo-one-meta.myx") && strings.Contains(flat, "demo-two-meta.myx")
	})
	// Tab on an empty console line still cycles focus (old behaviour).
	pressKey(tui, "\x03")
	if err := m.exec("load printer"); err != nil {
		t.Fatal(err)
	}
	if f := tui.focus(); f != 0 {
		t.Fatalf("focus = %d, want console", f)
	}
	pressKey(tui, keyTab)
	waitFor(t, "empty-line Tab cycles focus", func() bool { return tui.focus() != 0 })
}

// TestFullScreenConsoleRunNonBlocking checks that `run` in the full-screen
// console starts the module and returns immediately (a stdin-reading module
// would otherwise freeze the command line), prints the result when the run
// finishes, and that `wait` reports a still-running module instead of blocking.
func TestFullScreenConsoleRunNonBlocking(t *testing.T) {
	_, m, term, tui := newTUITest(t, 110, 32)
	if err := m.exec("load echo"); err != nil {
		t.Fatal(err)
	}
	initFrame(t, tui, term)
	start := time.Now()
	if err := m.exec("run 1"); err != nil {
		t.Fatalf("run 1: %v", err)
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("run 1 in the full-screen console blocked for %v; want immediate return", d)
	}
	waitFor(t, "run started notice in console", func() bool {
		rows := initFrame(t, tui, term)
		return strings.Contains(flattenPane(paneText(rows, tui.lastLayout.console)), "rungen1:startedfake/echo")
	})
	// The command line stays usable while the module runs.
	if err := m.exec("list"); err != nil {
		t.Fatalf("list while running: %v", err)
	}
	waitFor(t, "list works while module runs", func() bool {
		rows := initFrame(t, tui, term)
		return strings.Contains(flattenPane(paneText(rows, tui.lastLayout.console)), "1fake/echo")
	})
	// `wait 1` while it is still running reports state and returns immediately.
	start = time.Now()
	if err := m.exec("wait 1"); err != nil {
		t.Fatalf("wait 1 while running: %v", err)
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("wait 1 in the full-screen console blocked for %v; want hint", d)
	}
	waitFor(t, "wait hint for running module", func() bool {
		rows := initFrame(t, tui, term)
		return strings.Contains(flattenPane(paneText(rows, tui.lastLayout.console)), "isstillrunning")
	})
	// Ctrl+D in the module's pane closes its stdin -> run finishes -> result line.
	pressKey(tui, keyTab) // focus gen 1
	waitFor(t, "gen 1 focused", func() bool { return tui.focus() == 1 })
	pressKey(tui, "\x04")
	waitFor(t, "async run result printed after EOF", func() bool {
		rows := initFrame(t, tui, term)
		con := flattenPane(paneText(rows, tui.lastLayout.console))
		r, ok := findPane(tui.lastLayout, 1)
		return ok && strings.Contains(con, "rungen1:fake/echo()=42") && strings.Contains(paneText(rows, r), "exited 42")
	})
	// After completion `wait 1` prints the result synchronously.
	if err := m.exec("wait 1"); err != nil {
		t.Fatalf("wait 1 after finish: %v", err)
	}
	waitFor(t, "wait result after finish", func() bool {
		rows := initFrame(t, tui, term)
		return strings.Contains(flattenPane(paneText(rows, tui.lastLayout.console)), "waitgen1:fake/echo()=42")
	})
}

// TestConsoleGenerationsHelpAndHints checks the `help generations` page (what a
// generation and a route are) and the hints for switching to a missing id.
func TestConsoleGenerationsHelpAndHints(t *testing.T) {
	_, m, term, tui := newTUITest(t, 110, 32)
	initFrame(t, tui, term)
	// help generations explains generations vs routes.
	if err := m.exec("help generations"); err != nil {
		t.Fatalf("help generations: %v", err)
	}
	waitFor(t, "generations help page", func() bool {
		rows := initFrame(t, tui, term)
		flat := strings.ReplaceAll(strings.ReplaceAll(flattenPane(paneText(rows, tui.lastLayout.console)), "\n", ""), " ", "")
		return strings.Contains(flat, "unloadEVERYgeneration") && strings.Contains(flat, "Unrelatedmodulesdonotblockeachother")
	})
	// The Chinese half of `help generations` is in the console log too.
	tui.mu.Lock()
	raw := strings.Join(tui.console, "\n")
	tui.mu.Unlock()
	if !strings.Contains(raw, "generation 与 route") || !strings.Contains(raw, "默认路由") || !strings.Contains(raw, "命名路由") {
		t.Errorf("Chinese generations help page missing from the console log")
	}
	// Zero generations: switch explains to load an image first.
	err := m.exec("switch 2")
	if err == nil || !strings.Contains(err.Error(), "no generations are loaded") || !strings.Contains(err.Error(), "load") {
		t.Errorf("switch with zero generations = %v, want load-first hint", err)
	}
	// One generation: switch 2 explains that another image must be loaded first.
	if err := m.exec("load printer"); err != nil {
		t.Fatal(err)
	}
	err = m.exec("switch 2")
	if err == nil || !strings.Contains(err.Error(), "only gen 1 is loaded") || !strings.Contains(err.Error(), "load another image") {
		t.Errorf("switch 2 with one generation = %v, want load-another-image hint", err)
	}
	// Unloading the only generation works directly; then a missing id lists
	// the mapped generations (none).
	if err := m.exec("unload 1"); err != nil {
		t.Fatalf("unload only generation: %v", err)
	}
	err = m.exec("switch 9")
	if err == nil || !strings.Contains(err.Error(), "not found") || !strings.Contains(err.Error(), "no generations are loaded") {
		t.Errorf("switch 9 with none mapped = %v, want not-found/no-generations hint", err)
	}
	// Load two more; a missing id lists the mapped generations.
	if err := m.exec("load echo"); err != nil {
		t.Fatal(err)
	}
	if err := m.exec("load printer"); err != nil {
		t.Fatal(err)
	}
	err = m.exec("switch 9")
	if err == nil || !strings.Contains(err.Error(), "not found") || !strings.Contains(err.Error(), "loaded: 2, 3") {
		t.Errorf("switch 9 = %v, want not-found with loaded ids (2, 3)", err)
	}
}

// TestConsoleUnloadAllGenerations checks that every generation can be unloaded:
// the panes/tabs disappear, the console shows the welcome card again, there is
// no current generation, and loading a new image starts cleanly.
func TestConsoleUnloadAllGenerations(t *testing.T) {
	_, m, term, tui := newTUITest(t, 110, 32)
	if err := m.exec("load echo"); err != nil {
		t.Fatal(err)
	}
	if err := m.exec("start 1"); err != nil {
		t.Fatal(err)
	}
	initFrame(t, tui, term)
	if len(tui.lastLayout.modules) != 1 {
		t.Fatalf("expected 1 module pane, got %d", len(tui.lastLayout.modules))
	}
	// Running: unload refused with a hint, nothing changed.
	err := m.exec("unload 1")
	if err == nil || !strings.Contains(err.Error(), "still has references") || !strings.Contains(err.Error(), "eof 1") {
		t.Errorf("unload running = %v, want running hint", err)
	}
	// Let the module finish (EOF), then unload the only generation directly.
	if err := m.exec("eof 1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "gen 1 finished", func() bool {
		cg, err := m.gen(1)
		if err != nil {
			return false
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		return cg.running == nil && cg.last != nil
	})
	if err := m.exec("unload 1"); err != nil {
		t.Fatalf("unload only generation: %v", err)
	}
	// Zero panes/tabs; the welcome card is shown again; no current generation.
	waitFor(t, "all generations unloaded: welcome card, no panes", func() bool {
		rows := initFrame(t, tui, term)
		flat := strings.NewReplacer("\n", "", " ", "", "│", "", "─", "", "╭", "", "╮", "", "╰", "", "╯", "").Replace(framePlainText(rows))
		return len(tui.lastLayout.modules) == 0 && strings.Contains(flat, "welcome") &&
			strings.Contains(flat, "unloadgen1:ok") && !strings.Contains(rows[1], "fake/echo")
	})
	if cur := m.mgr.Current(); cur != 0 {
		t.Errorf("current generation after unloading all = %d, want 0", cur)
	}
	if err := m.exec("run"); err == nil || !strings.Contains(err.Error(), "no current generation") {
		t.Errorf("run with zero generations = %v, want no-current hint", err)
	}
	if err := m.exec("start"); err == nil || !strings.Contains(err.Error(), "no current generation") {
		t.Errorf("start with zero generations = %v, want no-current hint", err)
	}
	// switch to the retired gen explains it cannot become current; a missing
	// id with zero mapped generations explains to load first.
	if err := m.exec("switch 1"); err == nil || !strings.Contains(err.Error(), "retired") || !strings.Contains(err.Error(), "load an image") {
		t.Errorf("switch retired = %v, want retired/load hint", err)
	}
	if err := m.exec("switch 9"); err == nil || !strings.Contains(err.Error(), "no generations are loaded") {
		t.Errorf("switch with zero generations = %v, want load-first hint", err)
	}
	// focus on the unmapped generation explains it has no pane.
	if err := m.exec("focus 1"); err == nil || !strings.Contains(err.Error(), "unmapped") {
		t.Errorf("focus unmapped = %v, want unmapped hint", err)
	}
	// list still shows the unmapped generation for the record.
	if err := m.exec("list"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "list shows unmapped gen 1", func() bool {
		rows := initFrame(t, tui, term)
		flat := strings.NewReplacer("\n", "", " ", "", "│", "", "─", "", "╭", "", "╮", "", "╰", "", "╯", "").Replace(framePlainText(rows))
		return strings.Contains(flat, "1fake/echo") && strings.Contains(flat, "unmapped")
	})
	// Loading a fresh image works again: new generation, new pane, current.
	if err := m.exec("load printer"); err != nil {
		t.Fatalf("load after unloading all: %v", err)
	}
	waitFor(t, "new generation after unloading all", func() bool {
		rows := initFrame(t, tui, term)
		return len(tui.lastLayout.modules) == 1 && strings.Contains(rows[1], "2 fake/printer")
	})
	if err := m.exec("run 2"); err != nil {
		t.Fatalf("run new generation: %v", err)
	}
	waitFor(t, "new generation runs", func() bool {
		rows := initFrame(t, tui, term)
		r, ok := findPane(tui.lastLayout, 2)
		return ok && strings.Contains(paneText(rows, r), "printer-line-1")
	})
}
