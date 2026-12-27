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

// fakeTerm is a scripted Terminal for exercising the full-screen console
// multiplexer without a real terminal.
type fakeTerm struct {
	mu   sync.Mutex
	cols int
	rows int
	in   chan []byte
	out  bytes.Buffer
	raw  bool
}

var lastTerm *fakeTerm

func lastTermText() string {
	if lastTerm == nil {
		return ""
	}
	return lastTerm.text()
}

func newFakeTerm(cols, rows int) *fakeTerm {
	f := &fakeTerm{cols: cols, rows: rows, in: make(chan []byte, 64)}
	lastTerm = f
	return f
}

func (f *fakeTerm) Size() (int, int) { return f.cols, f.rows }
func (f *fakeTerm) EnterRaw() error  { f.mu.Lock(); f.raw = true; f.mu.Unlock(); return nil }
func (f *fakeTerm) LeaveRaw()        { f.mu.Lock(); f.raw = false; f.mu.Unlock() }
func (f *fakeTerm) Write(p []byte) (int, error) {
	f.mu.Lock()
	f.out.Write(p)
	f.mu.Unlock()
	return len(p), nil
}
func (f *fakeTerm) ReadInput(p []byte) (int, error) {
	b, ok := <-f.in
	if !ok {
		return 0, io.EOF
	}
	n := copy(p, b)
	if n < len(b) {
		// Very large chunks do not occur in these tests.
		panic("fakeTerm input chunk too large")
	}
	return n, nil
}

func (f *fakeTerm) send(s string) { f.in <- []byte(s) }

func (f *fakeTerm) text() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.out.String()
}

// lastFrame returns the rows of the most recent rendered frame.
func lastFrame(all string) []string {
	i := strings.LastIndex(all, "\x1b[H")
	if i < 0 {
		return nil
	}
	frame := strings.ReplaceAll(all[i+3:], "\x1b[K", "")
	return strings.Split(frame, "\r\n")
}

func frameText(rows []string) string { return strings.Join(rows, "\n") }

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
	t.Fatalf("timeout waiting for %s; last frame:\n%s", what, frameText(lastFrame(lastTermText())))
}

// paneRows extracts the rows belonging to one pane: from the pane header
// (matching headerSubstr) up to (not including) the next pane header.
func paneRows(rows []string, headerSubstr string) []string {
	start := -1
	for i, r := range rows {
		if strings.Contains(r, headerSubstr) {
			start = i
			break
		}
	}
	if start < 0 {
		return nil
	}
	end := len(rows)
	for i := start + 1; i < len(rows); i++ {
		if strings.HasPrefix(rows[i], "── ") {
			end = i
			break
		}
	}
	return rows[start:end]
}

// TestFullScreenConsoleMultiplexer drives the full-screen console with a fake
// terminal: management console and each module pane must show only their own
// output, Ctrl+] must switch which pane receives keys, keys typed in a module
// pane must reach only that module's stdin, and the host must exit only when
// the user quits (Ctrl+D on an empty command line here).
func TestFullScreenConsoleMultiplexer(t *testing.T) {
	h := setupTestHost(t)
	term := newFakeTerm(110, 30)
	var lineBuf bytes.Buffer
	m := newManager(h)
	m.lineWriter = &lineBuf
	setActiveManager(m)

	tui := newTUI(m, term)
	m.setTUI(tui)
	if err := term.EnterRaw(); err != nil {
		t.Fatal(err)
	}
	tui.start()

	// Load and start both modules through the management command path.
	for _, cmd := range []string{"load printer", "load echo", "start 1", "start 2"} {
		if err := m.exec(cmd); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
	}
	// printer finishes immediately; give the renderer a chance to paint.
	waitFor(t, "printer pane output", func() bool {
		return strings.Contains(frameText(lastFrame(term.text())), "printer-line-1")
	})

	// Focus console -> gen 1 (printer) -> gen 2 (echo) with Ctrl+]; keys then
	// go to gen 2's stdin only.
	term.send("\x1d")
	waitFor(t, "focus gen 1", func() bool {
		return strings.Contains(frameText(lastFrame(term.text())), "focus: gen 1")
	})
	term.send("\x1d")
	waitFor(t, "focus gen 2", func() bool {
		return strings.Contains(frameText(lastFrame(term.text())), "focus: gen 2")
	})
	term.send("hello\r")
	waitFor(t, "echo module output in its pane", func() bool {
		return strings.Contains(frameText(lastFrame(term.text())), "echo:hello")
	})
	rows := lastFrame(term.text())
	gen1 := frameText(paneRows(rows, "gen 1 fake/printer"))
	gen2 := frameText(paneRows(rows, "gen 2 fake/echo"))
	console := frameText(paneRows(rows, "console"))
	if gen1 == "" || gen2 == "" || console == "" {
		t.Fatalf("missing panes; frame:\n%s", frameText(rows))
	}
	if strings.Contains(gen1, "echo:hello") || strings.Contains(gen1, "started gen") {
		t.Errorf("gen 1 pane contains output that is not its own:\n%s", gen1)
	}
	if strings.Contains(gen2, "printer-line") || strings.Contains(gen2, "started gen") {
		t.Errorf("gen 2 pane contains output that is not its own:\n%s", gen2)
	}
	if strings.Contains(console, "echo:hello") || strings.Contains(console, "printer-line") {
		t.Errorf("console pane contains module output:\n%s", console)
	}
	if !strings.Contains(console, "started gen 1: fake/printer") || !strings.Contains(console, "started gen 2: fake/echo") {
		t.Errorf("console pane missing management results:\n%s", console)
	}
	if strings.Contains(gen1, "before-exit") {
		t.Errorf("unexpected content in gen 1 pane")
	}

	// Ctrl+] back to the console; type a management command (`focus 1`) and
	// check it takes effect; then quit with Ctrl+D on an empty line (the host
	// exits because the user asked it to).
	term.send("\x1d")
	waitFor(t, "focus console", func() bool {
		return strings.Contains(frameText(lastFrame(term.text())), "focus: console")
	})
	term.send("focus 1\r")
	select {
	case line := <-tui.cmdCh:
		if line != "focus 1" {
			t.Fatalf("console submitted %q, want %q", line, "focus 1")
		}
		if err := m.exec(line); err != nil {
			t.Fatalf("exec focus 1: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("console command line did not submit the typed command")
	}
	waitFor(t, "focus gen 1 via command", func() bool {
		return strings.Contains(frameText(lastFrame(term.text())), "focus: gen 1")
	})
	term.send("\x1d") // gen1 -> gen2
	waitFor(t, "focus gen 2 again", func() bool {
		return strings.Contains(frameText(lastFrame(term.text())), "focus: gen 2")
	})
	term.send("\x1d") // gen2 -> console
	waitFor(t, "focus console again", func() bool {
		return strings.Contains(frameText(lastFrame(term.text())), "focus: console")
	})
	term.send("\x04") // Ctrl+D on empty command line
	select {
	case <-tui.stopCh:
	case <-time.After(5 * time.Second):
		t.Fatal("console did not request quit after Ctrl+D on empty command line")
	}
	tui.stop()
	close(term.in)
	term.LeaveRaw()
	if len(lineBuf.Bytes()) != 0 {
		t.Errorf("full-screen console wrote to raw stdout: %q", lineBuf.String())
	}
}

// TestFullScreenConsoleQuitCommand drives runInteractive end to end with a
// fake terminal: startup images are loaded/started before the command loop,
// management commands typed on the console run, and `quit` makes the host
// exit while nothing was ever written to raw stdout (the renderer owns it).
func TestFullScreenConsoleQuitCommand(t *testing.T) {
	h := setupTestHost(t)
	term := newFakeTerm(100, 24)
	var lineBuf bytes.Buffer
	m := newManager(h)
	m.lineWriter = &lineBuf
	setActiveManager(m)
	done := make(chan error, 1)
	go func() {
		done <- m.runInteractive(term, func() error {
			_, err := m.loadGen("printer", true)
			if err != nil {
				return err
			}
			return nil
		})
	}()
	waitFor(t, "console prompt rendered", func() bool {
		return strings.Contains(term.text(), "myos> ")
	})
	term.send("load echo\r")
	waitFor(t, "echo module loaded", func() bool {
		return strings.Contains(frameText(lastFrame(term.text())), "gen 2 loaded: fake/echo")
	})
	term.send("quit\r")
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runInteractive: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("runInteractive did not exit after quit command")
	}
	close(term.in)
	if lineBuf.Len() != 0 {
		t.Errorf("full-screen console wrote to raw stdout: %q", lineBuf.String())
	}
}
