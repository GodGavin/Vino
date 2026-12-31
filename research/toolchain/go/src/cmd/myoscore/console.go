// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package myoscore

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// entryResultSuffix renders " = <r>" for entry functions that return a value.
// A plain Go program's entry is main.main, which returns nothing: the module
// prints its own output and the register value after the call is meaningless.
func entryResultSuffix(entry string, r int) string {
	if entry == "main.main" {
		return ""
	}
	return fmt.Sprintf(" = %d", r)
}

// entryFinishSuffix renders ": result=<r>" for entries that return a value;
// for a plain Go program's main.main entry there is no return value.
func entryFinishSuffix(entry string, r int) string {
	if entry == "main.main" {
		return ""
	}
	return fmt.Sprintf(": result=%d", r)
}

// CtlHost is the loader-side adapter used by the module-management console.
// The console owns generation and route policy and all terminal I/O; the host
// owns mapping images, calling module code and physically unmapping modules.
type CtlHost interface {
	// Load maps an image and registers it with the host, returning its entry
	// name/address and an opaque token used by Sym/Unload.
	Load(path string) (entryName string, entryAddr uintptr, token any, err error)
	// Call invokes a module function with the host ABI wrapper.
	Call(addr uintptr, a, b int) int
	// Sym resolves a module symbol by name.
	Sym(token any, name string) (uintptr, bool)
	// Deps returns human-readable dependency lines for a loaded module (the
	// module image's declared deps and whether/how they resolved).
	Deps(token any) []string
	// Dependents returns the module names of loaded modules that depend on the
	// module identified by token (used to refuse retiring/unloading a module
	// that another loaded module still requires).
	Dependents(token any) []string
	// Unload physically unmaps a retired module; it must refuse (error) when
	// a goroutine, heap object or global still references the module.
	Unload(token any) error
	// Hold registers a host-side uintptr reference to addr; Drop removes it.
	// Used to demonstrate conservative physical-unload refusal.
	Hold(addr uintptr)
	Drop(addr uintptr)
}

// ModuleNamer is optionally implemented by a CtlHost that knows the module
// name stored in a loaded image (the Go module path, e.g. "myos/wecron").
// The console shows it in `list`, tabs and pane titles so generations of
// different modules are distinguishable.
type ModuleNamer interface {
	ModuleName(token any) string
}

func hostModuleName(h CtlHost, tok any) string {
	if n, ok := h.(ModuleNamer); ok {
		return n.ModuleName(tok)
	}
	return ""
}

type ctlGen struct {
	id         uint64
	gen        *Generation
	path       string
	entryName  string
	moduleName string
	entryAddr uintptr
	token     any
	unmapped  bool
	held      bool

	vt      *moduleVT  // this generation's own terminal
	running *moduleRun // non-nil while its entry is executing
	last    *moduleRun // most recent completed run
}

type moduleRun struct {
	done   chan struct{}
	result int
	err    error
}

// Manager is the single-process module manager: it owns generations, routes,
// module virtual terminals and the management console sink.
//
// Module execution model: starting a module calls its entry in its own
// goroutine and returns; the module runs until it returns, panics, calls
// os.Exit (intercepted), or its stdin is closed and it decides to exit.
// Nothing about the module's behavior depends on a host "mode": a module that
// keeps running keeps running, and a module that returns is simply finished.
// While modules run, the management console stays available.
type Manager struct {
	host CtlHost
	mgr  *GenerationManager

	mu        sync.Mutex
	gens      map[uint64]*ctlGen
	order     []uint64
	routeHeld map[string]uint64

	vtMu sync.RWMutex
	vts  map[uint64]*moduleVT

	tuiMu sync.RWMutex
	tui   *tuiState

	outMu sync.Mutex
	// lineWriter is where line-mode console and prefixed module output go
	// (os.Stdout in production; a buffer in tests).
	lineWriter io.Writer
}

func newManager(host CtlHost) *Manager {
	return &Manager{
		host:       host,
		mgr:        NewGenerationManager(),
		gens:       map[uint64]*ctlGen{},
		routeHeld:  map[string]uint64{},
		vts:        map[uint64]*moduleVT{},
		lineWriter: os.Stdout,
	}
}

func (m *Manager) setTUI(t *tuiState) {
	m.tuiMu.Lock()
	m.tui = t
	m.tuiMu.Unlock()
}

func (m *Manager) getTUI() *tuiState {
	m.tuiMu.RLock()
	t := m.tui
	m.tuiMu.RUnlock()
	return t
}

func (m *Manager) vtOf(id uint64) *moduleVT {
	m.vtMu.RLock()
	v := m.vts[id]
	m.vtMu.RUnlock()
	return v
}

// out prints one management-console message: to the console pane in the
// full-screen console, or to stdout in line mode.
func (m *Manager) out(format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	if t := m.getTUI(); t != nil {
		t.appendConsole(text)
		return
	}
	m.outMu.Lock()
	writeOut(m.lineWriter, text)
	m.outMu.Unlock()
}

// writeOut writes line-mode console/module output to w. When w is the real
// stdout/stderr it writes the fd directly (bypassing os.MyOSStdioHook): module
// output lines are printed from the module's own goroutine, which carries the
// module tag, so a normal os.Stdout.Write would be routed back into the
// module's virtual terminal.
func writeOut(w io.Writer, s string) {
	if f, ok := w.(*os.File); ok && (f == os.Stdout || f == os.Stderr) {
		rawWriteFile(f, []byte(s))
		return
	}
	_, _ = io.WriteString(w, s)
}

// moduleLine prints one module output line in line mode, prefixed with the
// generation it came from so management output and every module's output stay
// distinguishable; in the full-screen console module output only goes to its
// own pane.
func (m *Manager) moduleLine(id uint64, line string) {
	if m.getTUI() != nil {
		return
	}
	m.outMu.Lock()
	writeOut(m.lineWriter, fmt.Sprintf("[gen %d] %s\n", id, line))
	m.outMu.Unlock()
}

func (m *Manager) onVTChanged() {
	if t := m.getTUI(); t != nil {
		t.notifyRender()
	}
}

// ---------------- module execution ----------------

// invoke calls a module function with the module generation tag set on the
// current goroutine (and inherited by goroutines the module creates, so their
// stdout/stderr/stdin stay on the same module's virtual terminal), and turns
// module panics and os.Exit requests into errors. Module code can therefore
// never terminate the host.
func (m *Manager) invoke(addr uintptr, tag uint64, a, b int) (r int, err error) {
	if tag != 0 {
		runtime.MyOSSetModule(int32(tag))
		defer runtime.MyOSSetModule(0)
	}
	defer func() {
		if rec := recover(); rec != nil {
			if me, ok := rec.(ModuleExitPanic); ok {
				err = fmt.Errorf("module requested exit (code %d): ignored, host keeps running", me.Code)
				return
			}
			err = fmt.Errorf("module panic: %v", rec)
		}
	}()
	r = m.host.Call(addr, a, b)
	return r, nil
}

// startModule starts generation cg's entry in its own goroutine and returns
// immediately with a run handle. The module keeps running for as long as it
// wants; on return/panic/exit the run is marked finished. The host never
// alters a module's own execution: a continuous module keeps running, a
// module that returns is finished.
func (m *Manager) startModule(cg *ctlGen) (*moduleRun, error) {
	m.mu.Lock()
	if cg.unmapped {
		m.mu.Unlock()
		return nil, fmt.Errorf("generation %d is unmapped", cg.id)
	}
	if cg.running != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("generation %d is already running", cg.id)
	}
	run := &moduleRun{done: make(chan struct{})}
	cg.running = run
	addr := cg.entryAddr
	id := cg.id
	name := cg.entryName
	m.mu.Unlock()

	go func() {
		r, err := m.invoke(addr, id, 0, 0)
		run.result, run.err = r, err
		if cg.vt != nil {
			cg.vt.FlushPartial()
		}
		m.mu.Lock()
		if cg.running == run {
			cg.running = nil
		}
		cg.last = run
		m.mu.Unlock()
		// Emit the finish line before signalling done, so a `run`/`wait`
		// command (or the next scripted command, e.g. retire/unload) only
		// proceeds once this goroutine has finished all its work: the
		// generation really is quiet by the time done closes.
		if err != nil {
			m.out("gen %d (%s) finished with error: %v\n", id, name, err)
		} else {
			m.out("gen %d (%s) finished%s\n", id, name, entryFinishSuffix(name, r))
		}
		close(run.done)
	}()
	return run, nil
}

// ---------------- console entry point ----------------

// errCtlQuit stops the command interpreter.
var errCtlQuit = fmt.Errorf("quit")

func stdinIsTerminal() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

func stdoutIsTerminal() bool {
	fi, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// RunConsole is the host's single module-management entry point.
//
//   - scriptPath != "" (and not "-"): execute management commands from that
//     script file, line mode (module output is printed as "[gen N] ..." lines,
//     management output plain); module stdin is fed with the `input` command.
//   - scriptPath == "" or "-": if stdin and stdout are terminals, run the
//     full-screen console (management console pane + one pane per module, own
//     input/output per module, Ctrl+] switches focus, Ctrl+D on an empty
//     command line exits); otherwise read management commands from stdin in
//     line mode.
//
// initial lists image files to load and start before the console loop; each
// gets its own generation and virtual terminal and runs in its own goroutine.
func RunConsole(host CtlHost, scriptPath string, initial []string, out io.Writer) error {
	m := newManager(host)
	if out != nil {
		m.lineWriter = out
	}
	InstallStdioHook()
	setActiveManager(m)
	defer setActiveManager(nil)

	loadInitial := func() error {
		for i, p := range initial {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			cg, err := m.loadGen(p, i == 0)
			if err != nil {
				return err
			}
			m.out("gen %d loaded: %s\n", cg.id, cg.entryName)
			if _, err := m.startModule(cg); err != nil {
				return err
			}
			m.out("started gen %d: %s\n", cg.id, cg.entryName)
		}
		return nil
	}

	if scriptPath != "" && scriptPath != "-" {
		f, err := os.Open(scriptPath)
		if err != nil {
			return err
		}
		defer f.Close()
		if err := loadInitial(); err != nil {
			return err
		}
		return m.runScript(f, true)
	}
	if stdinIsTerminal() && stdoutIsTerminal() {
		if term, err := newTerminal(); err == nil {
			return m.runInteractive(term, loadInitial)
		}
	}
	if err := loadInitial(); err != nil {
		return err
	}
	return m.runScript(os.Stdin, true)
}

// runScript executes management commands from r. When echo is true each
// command is echoed as "myos> <line>" first (script/pipe mode).
func (m *Manager) runScript(r io.Reader, echo bool) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for {
		if !sc.Scan() {
			break
		}
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if echo {
			m.out("myos> %s\n", line)
		}
		if err := m.exec(line); err != nil {
			if err == errCtlQuit {
				break
			}
			m.out("error: %v\n", err)
		}
	}
	return sc.Err()
}

// ---------------- state helpers ----------------

func (m *Manager) gen(id uint64) (*ctlGen, error) {
	m.mu.Lock()
	cg := m.gens[id]
	m.mu.Unlock()
	if cg == nil {
		return nil, fmt.Errorf("generation %d not found (loaded: %s; 'load <image>' creates a new generation, 'list' shows all)", id, m.loadedIDs())
	}
	return cg, nil
}

func (m *Manager) currentGen() (uint64, error) {
	id := m.mgr.Current()
	if id == 0 {
		return 0, fmt.Errorf("no current generation (load an image first, e.g. 'load mod95'; 'list' shows loaded generations)")
	}
	return id, nil
}

// prepareWait is called before a command blocks waiting for a module run. The
// line-mode console (ctl script / piped stdin) has no live keyboard: a module
// that reads stdin would wait forever and the host would deadlock. Closing its
// stdin (EOF) lets it finish. In the full-screen console the user can still
// type into the module's pane, so stdin stays open there.
func (m *Manager) prepareWait(cg *ctlGen) {
	if cg == nil || cg.vt == nil {
		return
	}
	if m.getTUI() == nil {
		cg.vt.CloseInput()
	}
}

// loadedIDs returns the loaded generation ids in load order as a string
// ("1, 2"), for error messages.
func (m *Manager) loadedIDs() string {
	order := m.orderSnapshot()
	parts := make([]string, 0, len(order))
	for _, id := range order {
		cg, err := m.gen(id)
		if err != nil || cg.unmapped {
			continue // unmapped generations have no pane and are not selectable
		}
		parts = append(parts, strconv.FormatUint(id, 10))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}

// refsOf returns the current caller reference count of a generation.
func (m *Manager) refsOf(id uint64) uint64 {
	if cg, err := m.gen(id); err == nil && cg.gen != nil {
		if n := cg.gen.Refs(); n > 0 {
			return uint64(n)
		}
	}
	return 0
}

func (m *Manager) loadGen(path string, switchTo bool) (*ctlGen, error) {
	// Accept bare image names (mod98 / mod98-meta.myx) and paths relative to
	// the repository root, so the console works from any working directory.
	path = resolveImagePath(path)
	name, addr, tok, err := m.host.Load(path)
	if err != nil {
		return nil, err
	}
	g := m.mgr.Add(name)
	cg := &ctlGen{id: g.ID, gen: g, path: path, entryName: name, moduleName: hostModuleName(m.host, tok), entryAddr: addr, token: tok}
	cg.vt = newModuleVT(cg.id, m.moduleLine, m.onVTChanged)
	m.mu.Lock()
	m.gens[cg.id] = cg
	m.order = append(m.order, cg.id)
	m.mu.Unlock()
	m.vtMu.Lock()
	m.vts[cg.id] = cg.vt
	m.vtMu.Unlock()
	// update always switches; a plain load becomes the default route only when
	// there is no current generation yet, so `load mod95` followed by `start`
	// works without an explicit `activate`.
	if switchTo || m.mgr.Current() == 0 {
		if err := m.mgr.Activate(g.ID); err != nil {
			return nil, err
		}
	}
	return cg, nil
}

// clearConsole clears the management console pane (the `clear`/`cls` command
// and Ctrl+L). In line mode there is nothing to clear; the script log stays.
func (m *Manager) clearConsole() {
	if tui := m.getTUI(); tui != nil {
		tui.clearConsoleLog()
		tui.setNotice("console cleared")
	}
}

func (m *Manager) orderSnapshot() []uint64 {
	m.mu.Lock()
	out := append([]uint64(nil), m.order...)
	m.mu.Unlock()
	return out
}

// loadedCount reports how many generations are loaded (mapped or unmapped);
// Ctrl+D on an empty console line only exits the host when this is zero.
func (m *Manager) loadedCount() int {
	m.mu.Lock()
	n := len(m.order)
	m.mu.Unlock()
	return n
}

func (m *Manager) runStateLocked(cg *ctlGen) string {
	switch {
	case cg.running != nil:
		return "running"
	case cg.last == nil:
		return "-"
	case cg.last.err != nil:
		return "error"
	default:
		return "exited=" + strconv.Itoa(cg.last.result)
	}
}

// ---------------- command interpreter ----------------

func (st *Manager) exec(line string) error {
	m := st
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return nil
	}
	cmd := fields[0]
	arg := func(i int) string {
		if i < len(fields) {
			return fields[i]
		}
		return ""
	}
	idArg := func(i int, def uint64) (uint64, error) {
		s := arg(i)
		if s == "" {
			return def, nil
		}
		v, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("bad generation id %q", s)
		}
		return v, nil
	}
	switch cmd {
	case "clear", "cls":
		m.clearConsole()
		return nil
	case "help", "?":
		return m.printHelp(arg(1))
	case "quit", "exit":
		return errCtlQuit
	case "echo":
		m.out("%s\n", strings.TrimSpace(strings.TrimPrefix(line, "echo")))
	case "sleep":
		ms, _ := strconv.Atoi(arg(1))
		time.Sleep(time.Duration(ms) * time.Millisecond)
	case "load", "update":
		if len(fields) < 2 {
			return fmt.Errorf("usage: %s <image.myx>  (e.g. %s mod98, or a path; Tab completes image names and paths)", cmd, cmd)
		}
		cg, err := m.loadGen(fields[1], cmd == "update")
		if err != nil {
			msg := err.Error()
			low := strings.ToLower(msg)
			if strings.Contains(low, "cannot find") || strings.Contains(low, "no such file") || strings.Contains(low, "does not exist") {
				return fmt.Errorf("cannot load %q: %v (image not found; use a bare image name like 'mod98', a path relative to the current directory or the repository root, or press Tab to complete; see 'help load')", fields[1], err)
			}
			return fmt.Errorf("cannot load %q: %v", fields[1], err)
		}
		if cmd == "update" {
			m.out("gen %d loaded and switched: %s\n", cg.id, cg.entryName)
		} else {
			m.out("gen %d loaded: %s\n", cg.id, cg.entryName)
		}
	case "activate", "switch":
		id, err := idArg(1, 0)
		if err != nil {
			return err
		}
		if id == 0 {
			return fmt.Errorf("usage: %s <generation-id>", cmd)
		}
		if err := m.mgr.Activate(id); err != nil {
			if st, ok := m.mgr.State(id); ok && st == GenRetired {
				if cg, gerr := m.gen(id); gerr == nil && cg.unmapped {
					return fmt.Errorf("generation %d is unmapped/retired and cannot become current; load an image (e.g. 'load mod98') to get a new generation, or 'switch <mapped-id>'", id)
				}
				return fmt.Errorf("generation %d is retired and cannot become current; load an image (e.g. 'load mod98') to get a new generation, or 'switch <mapped-id>'", id)
			}
			if strings.Contains(err.Error(), "not found") {
				loaded := m.loadedIDs()
				if loaded == "none" {
					return fmt.Errorf("generation %d not found: no generations are loaded; load an image first (e.g. 'load mod98'), then 'switch <id>' - or 'quit' to exit the host", id)
				}
				if !strings.Contains(loaded, ",") {
					return fmt.Errorf("generation %d not found: only gen %s is loaded; load another image first (e.g. 'load mod95'), then 'switch <new-id>' - or 'quit' to exit the host (process exit releases mappings)", id, loaded)
				}
				return fmt.Errorf("generation %d not found (loaded: %s); 'list' shows all generations, 'load <image>' creates a new one", id, loaded)
			}
			return err
		}
		m.out("default route -> gen %d\n", id)
	case "rollback":
		if err := m.mgr.Rollback(); err != nil {
			return err
		}
		m.out("default route rolled back -> gen %d\n", m.mgr.Current())
	case "start":
		def, err := m.currentGen()
		if err != nil && arg(1) == "" {
			return err
		}
		id, err := idArg(1, def)
		if err != nil {
			return err
		}
		cg, err := m.gen(id)
		if err != nil {
			return err
		}
		if _, err := m.startModule(cg); err != nil {
			return err
		}
		m.out("started gen %d: %s\n", id, cg.entryName)
	case "run":
		def, err := m.currentGen()
		if err != nil && arg(1) == "" {
			return err
		}
		id, err := idArg(1, def)
		if err != nil {
			return err
		}
		cg, err := m.gen(id)
		if err != nil {
			return err
		}
		run, err := m.startModule(cg)
		if err != nil {
			return err
		}
		if m.getTUI() != nil {
			// Full-screen console: do not block the command line while the module
			// runs. A module that reads stdin (like mod98) would otherwise keep
			// the console "silent" until its pane gets input + Ctrl+D. The result
			// line is printed when the run finishes; 'wait N' reports it too.
			m.out("run gen %d: started %s (running in background - result prints when it finishes; 'eof %d' or Ctrl+D in the module's pane closes its stdin; modules that read stdin finish on EOF)\n", id, cg.entryName, id)
			go func(id uint64, entry string, run *moduleRun) {
				<-run.done
				if run.err != nil {
					m.out("error: gen %d (%s): %v\n", id, entry, run.err)
					return
				}
				m.out("run gen %d: %s()%s\n", id, entry, entryResultSuffix(entry, run.result))
			}(id, cg.entryName, run)
			return nil
		}
		m.prepareWait(cg)
		<-run.done
		if run.err != nil {
			return fmt.Errorf("gen %d (%s): %v", id, cg.entryName, run.err)
		}
		m.out("run gen %d: %s()%s\n", id, cg.entryName, entryResultSuffix(cg.entryName, run.result))
	case "wait":
		def, err := m.currentGen()
		if err != nil && arg(1) == "" {
			return err
		}
		id, err := idArg(1, def)
		if err != nil {
			return err
		}
		cg, err := m.gen(id)
		if err != nil {
			return err
		}
		m.mu.Lock()
		run := cg.running
		if run == nil {
			run = cg.last
		}
		m.mu.Unlock()
		if run == nil {
			return fmt.Errorf("generation %d has not been started", id)
		}
		if m.getTUI() != nil {
			// Full-screen console: never block the command line on a module that
			// may still be waiting for input; report its state instead.
			select {
			case <-run.done:
			default:
				m.out("gen %d (%s) is still running; focus its pane and press Ctrl+D (EOF) or run 'eof %d' - the result prints when it finishes\n", id, cg.entryName, id)
				return nil
			}
		}
		m.prepareWait(cg)
		<-run.done
		if run.err != nil {
			return fmt.Errorf("gen %d (%s): %v", id, cg.entryName, run.err)
		}
		m.out("wait gen %d: %s()%s\n", id, cg.entryName, entryResultSuffix(cg.entryName, run.result))
	case "input":
		if len(fields) < 3 {
			return fmt.Errorf("usage: input <generation-id> <text...>")
		}
		id, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			return fmt.Errorf("bad generation id %q", fields[1])
		}
		cg, err := m.gen(id)
		if err != nil {
			return err
		}
		text := strings.Join(fields[2:], " ") + "\n"
		cg.vt.Feed([]byte(text))
		m.out("input gen %d: queued %d bytes for its stdin\n", id, len(text))
	case "eof":
		id, err := idArg(1, 0)
		if err != nil {
			return err
		}
		if id == 0 {
			return fmt.Errorf("usage: eof <generation-id>")
		}
		cg, err := m.gen(id)
		if err != nil {
			return err
		}
		cg.vt.CloseInput()
		if cg.running != nil {
			m.out("eof gen %d: stdin closed (the module finishes when it reads EOF; a module that does not read stdin keeps running)\n", id)
		} else {
			m.out("eof gen %d: stdin closed\n", id)
		}
	case "focus":
		t := m.getTUI()
		if t == nil {
			return fmt.Errorf("focus requires the full-screen console (interactive terminal)")
		}
		target := arg(1)
		if target == "" || target == "console" {
			t.setFocus(0)
			m.out("focus -> console\n")
			return nil
		}
		id, err := strconv.ParseUint(target, 10, 64)
		if err != nil {
			return fmt.Errorf("bad focus target %q (use 'console' or a generation id)", target)
		}
		if cg, gerr := m.gen(id); gerr != nil || cg == nil {
			return fmt.Errorf("generation %d not found", id)
		} else if cg.unmapped {
			return fmt.Errorf("generation %d is unmapped (its pane was removed); focus a loaded generation or 'console'", id)
		}
		t.setFocus(id)
		m.out("focus -> gen %d\n", id)
	case "acquire":
		id, err := idArg(1, m.mgr.Current())
		if err != nil {
			return err
		}
		var g *Generation
		if arg(1) == "" {
			g, err = m.mgr.Acquire()
		} else {
			g, err = m.mgr.AcquireID(id)
		}
		if err != nil {
			return err
		}
		m.out("acquire gen %d: refs=%d\n", g.ID, g.Refs())
	case "release":
		id, err := idArg(1, m.mgr.Current())
		if err != nil {
			return err
		}
		cg, err := m.gen(id)
		if err != nil {
			return err
		}
		m.mgr.Release(cg.gen)
		m.out("release gen %d: refs=%d\n", id, cg.gen.Refs())
	case "drain":
		id, err := idArg(1, 0)
		if err != nil {
			return err
		}
		if id == 0 {
			return fmt.Errorf("usage: drain <generation-id>")
		}
		if err := m.mgr.Drain(id); err != nil {
			if st, ok := m.mgr.State(id); ok {
				switch st {
				case GenActive:
					return fmt.Errorf("drain gen %d: it is Active (current default route or routed); 'drain' only waits on a Draining/Retired generation - if refs=0 just 'retire %d' directly (or 'unload %d'), or switch the default route away first", id, id, id)
				case GenReady:
					return fmt.Errorf("drain gen %d: it is Ready (refs=0, never current); nothing to wait for - just 'retire %d' or 'unload %d' directly", id, id, id)
				}
			}
			return err
		}
		m.out("drained gen %d: refs=0\n", id)
	case "retire":
		id, err := idArg(1, 0)
		if err != nil {
			return err
		}
		if id == 0 {
			return fmt.Errorf("usage: retire <generation-id>")
		}
		if cgDep, derr := m.gen(id); derr == nil {
			if deps := m.host.Dependents(cgDep.token); len(deps) > 0 {
				return fmt.Errorf("retire gen %d: still required by loaded module(s) %s; unload them first", id, strings.Join(deps, ", "))
			}
		}
		wasCurrent := m.mgr.Current() == id
		if err := m.mgr.Retire(id); err != nil {
			msg := err.Error()
			if strings.Contains(msg, "busy") {
				// Keep the "generation busy" prefix (scripts match it) and add
				// the actionable tail.
				return fmt.Errorf("generation busy (refs=%d): gen %d still has caller references; release them first ('release %d' or 'route release <name>'), then 'retire %d'", m.refsOf(id), id, id, id)
			}
			if st, ok := m.mgr.State(id); ok && st == GenRetired {
				return fmt.Errorf("retire gen %d: it is already retired; 'unload %d' releases its mapping", id, id)
			}
			for name, rid := range m.mgr.Routes() {
				if rid == id {
					return fmt.Errorf("retire gen %d: named route %q still points at it; move the route first ('route set %s <other-id>'), then retire it", id, name, name)
				}
			}
			return err
		}
		m.out("retired gen %d\n", id)
		if wasCurrent {
			m.out("default route cleared: no current generation (use 'activate <id>' or 'load <image>' to set one)\n")
		}
	case "hold":
		id, err := idArg(1, 0)
		if err != nil {
			return err
		}
		cg, err := m.gen(id)
		if err != nil {
			return err
		}
		m.host.Hold(cg.entryAddr)
		cg.held = true
		m.out("hold gen %d: host-side uintptr reference registered\n", id)
	case "drop":
		id, err := idArg(1, 0)
		if err != nil {
			return err
		}
		cg, err := m.gen(id)
		if err != nil {
			return err
		}
		m.host.Drop(cg.entryAddr)
		cg.held = false
		m.out("drop gen %d: host-side reference removed\n", id)
	case "unload":
		id, err := idArg(1, 0)
		if err != nil {
			return err
		}
		if id == 0 {
			return fmt.Errorf("usage: unload <generation-id>")
		}
		cg, err := m.gen(id)
		if err != nil {
			return err
		}
		if cg.unmapped {
			return fmt.Errorf("generation %d is already unmapped", id)
		}
		if deps := m.host.Dependents(cg.token); len(deps) > 0 {
			return fmt.Errorf("unload refused: generation %d (%s) is still required by loaded module(s) %s; unload them first", id, cg.entryName, strings.Join(deps, ", "))
		}
		m.mu.Lock()
		running := cg.running != nil
		heldRef := cg.held
		m.mu.Unlock()
		if running {
			return fmt.Errorf("unload refused: module still has references (module goroutine is running); let the module finish first ('eof %d' or Ctrl+D in its pane / 'wait %d'), then unload", id, id)
		}
		// No separate 'retire' step is needed: if the generation is not Retired
		// yet (Ready, Draining, or the current default route), retire it now.
		// Retiring the current generation clears the default route; unmapping
		// every generation is allowed (the console then shows the welcome card).
		state, _ := m.mgr.State(id)
		wasCurrent := m.mgr.Current() == id
		if state != GenRetired {
			if rerr := m.mgr.Retire(id); rerr != nil {
				if strings.Contains(rerr.Error(), "busy") {
					return fmt.Errorf("unload refused: generation %d still has caller references (refs=%d); release them first ('release %d' or 'route release <name>'), then unload", id, m.refsOf(id), id)
				}
				for name, rid := range m.mgr.Routes() {
					if rid == id {
						return fmt.Errorf("unload refused: named route %q still points at gen %d; move the route first ('route set %s <other-id>'), then unload", name, id, name)
					}
				}
				return fmt.Errorf("unload refused: %v", rerr)
			}
			m.out("retired gen %d (before unload)\n", id)
			if wasCurrent {
				m.out("default route cleared: no current generation (use 'activate <id>' or 'load <image>' to set one)\n")
			}
		}
		addr := cg.entryAddr
		cg.entryAddr = 0
		// A module goroutine that has just finished can still be cached in the
		// runtime's gFree list for a moment; give a transient "still has
		// references" refusal a few GC+scheduling cycles before rejecting.
		attempts := 12
		if heldRef {
			attempts = 1 // a deliberate host reference is a definitive refusal
		}
		var unloadErr error
		for attempt := 0; attempt < attempts; attempt++ {
			unloadErr = m.host.Unload(cg.token)
			if unloadErr == nil || !strings.Contains(unloadErr.Error(), "references") {
				break
			}
			if attempt+1 < attempts && os.Getenv("MYOS_UNLOAD_DEBUG") != "" {
				m.out("unload gen %d: refused on attempt %d (%v); retrying after GC\n", id, attempt+1, unloadErr)
			}
			// The transient references (a finished module goroutine cached in
			// the runtime's gFree list, a loader-side heap object awaiting
			// collection) clear after a couple of GC cycles; give them a
			// generous window before rejecting.
			runtime.GC()
			runtime.Gosched()
			time.Sleep(20 * time.Millisecond)
			runtime.GC()
		}
		if unloadErr != nil {
			cg.entryAddr = addr
			msg := unloadErr.Error()
			switch {
			case heldRef:
				return fmt.Errorf("unload refused: %w (this generation is held by a host uintptr reference: run 'drop %d' first, then unload)", unloadErr, id)
			case m.refsOf(id) > 0:
				return fmt.Errorf("unload refused: %w (refs=%d: release the references first with 'release %d' or 'route release <name>', then unload)", unloadErr, m.refsOf(id), id)
			}
			if strings.Contains(msg, "references") {
				return fmt.Errorf("unload refused: %w (the mapping is still referenced from outside the module: either a newer generation of the same module shares canonical Go types/itabs with it (unload the newer generation first), or a host-global registry the module touched at load time still holds one of its values - e.g. a platform module that registered a database/sql driver via init(), or an all-in-one module that registered its own driver; such modules are kept mapped and released at process exit: use 'retire <id>' (or 'quit'); unrelated modules never reference each other; see 'help unload')", unloadErr)
			}
			return fmt.Errorf("unload refused: %w", unloadErr)
		}
		cg.unmapped = true
		m.vtMu.Lock()
		delete(m.vts, id)
		m.vtMu.Unlock()
		m.out("unload gen %d: ok (mapping released)\n", id)
		if tui := m.getTUI(); tui != nil {
			tui.onGenUnmapped(id)
		}
	case "list":
		m.mu.Lock()
		type row struct {
			id, refs   uint64
			entry      string
			moduleName string
			state      GenerationState
			run        string
			flags      string
			refsInt64  int64
		}
		rows := make([]row, 0, len(m.order))
		routes := m.mgr.Routes()
		showModule := false
		for _, id := range m.order {
			if cg := m.gens[id]; cg != nil && cg.moduleName != "" {
				showModule = true
				break
			}
		}
		for _, id := range m.order {
			cg := m.gens[id]
			state, _ := m.mgr.State(id)
			flags := ""
			if id == m.mgr.Current() {
				flags += " current"
			}
			for name, rid := range routes {
				if rid == id {
					flags += " route:" + name
				}
			}
			if cg.held {
				flags += " held"
			}
			if cg.unmapped {
				flags += " unmapped"
			}
			rows = append(rows, row{id: id, entry: cg.entryName, moduleName: cg.moduleName, state: state, refsInt64: cg.gen.Refs(), run: m.runStateLocked(cg), flags: flags})
		}
		m.mu.Unlock()
		if showModule {
			m.out("id  module              entry                          state     refs  run       flags\n")
			for _, r := range rows {
				mod := r.moduleName
				if mod == "" {
					mod = "-"
				}
				m.out("%-3d %-19s %-30s %-9s %-5d %-9s%s\n", r.id, mod, r.entry, stateString(r.state), r.refsInt64, r.run, r.flags)
			}
		} else {
			m.out("id  entry                          state     refs  run       flags\n")
			for _, r := range rows {
				m.out("%-3d %-30s %-9s %-5d %-9s%s\n", r.id, r.entry, stateString(r.state), r.refsInt64, r.run, r.flags)
			}
		}
	case "deps":
		id, err := idArg(1, m.mgr.Current())
		if err != nil {
			return err
		}
		cg, err := m.gen(id)
		if err != nil {
			return err
		}
		lines := m.host.Deps(cg.token)
		if len(lines) == 0 {
			m.out("deps gen %d (%s): none (host imports only)\n", id, cg.entryName)
		} else {
			m.out("deps gen %d (%s):\n", id, cg.entryName)
			for _, l := range lines {
				m.out("  %s\n", l)
			}
		}
	case "status":
		m.out("current=%d previous=%d\n", m.mgr.Current(), m.mgr.Previous())
		routes := m.mgr.Routes()
		names := make([]string, 0, len(routes))
		for n := range routes {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			m.out("route %s -> gen %d\n", n, routes[n])
		}
		m.mu.Lock()
		for _, id := range m.order {
			cg := m.gens[id]
			if cg.held {
				m.out("held gen %d (%s)\n", id, cg.entryName)
			}
		}
		m.mu.Unlock()
	case "route":
		return m.execRoute(fields)
	case "call":
		id, err := idArg(1, 0)
		if err != nil {
			return err
		}
		if id == 0 || len(fields) < 3 {
			return fmt.Errorf("usage: call <generation-id> <symbol> [a] [b]")
		}
		cg, err := m.gen(id)
		if err != nil {
			return err
		}
		if cg.unmapped {
			return fmt.Errorf("generation %d is unmapped", id)
		}
		addr, ok := m.host.Sym(cg.token, fields[2])
		if !ok {
			return fmt.Errorf("symbol %q not found in generation %d", fields[2], id)
		}
		a, _ := strconv.Atoi(arg(3))
		b, _ := strconv.Atoi(arg(4))
		r, err := m.invoke(addr, id, a, b)
		if err != nil {
			return fmt.Errorf("gen %d (%s): %v", id, cg.entryName, err)
		}
		m.out("call gen %d %s(%d,%d) = %d\n", id, fields[2], a, b, r)
	default:
		return fmt.Errorf("unknown command %q (try help)", cmd)
	}
	return nil
}

func (st *Manager) execRoute(fields []string) error {
	m := st
	sub := ""
	if len(fields) > 1 {
		sub = fields[1]
	}
	switch sub {
	case "list":
		routes := m.mgr.Routes()
		names := make([]string, 0, len(routes))
		for n := range routes {
			names = append(names, n)
		}
		sort.Strings(names)
		if len(names) == 0 {
			m.out("no named routes\n")
		}
		for _, n := range names {
			m.out("route %s -> gen %d\n", n, routes[n])
		}
	case "set", "switch":
		if len(fields) < 4 {
			return fmt.Errorf("usage: route %s <name> <generation-id>", sub)
		}
		id, err := strconv.ParseUint(fields[3], 10, 64)
		if err != nil {
			return fmt.Errorf("bad generation id %q", fields[3])
		}
		if err := m.mgr.SetRoute(fields[2], id); err != nil {
			return err
		}
		m.out("route %s -> gen %d\n", fields[2], id)
	case "rollback":
		if len(fields) < 3 {
			return fmt.Errorf("usage: route rollback <name>")
		}
		if err := m.mgr.RollbackRoute(fields[2]); err != nil {
			return err
		}
		routes := m.mgr.Routes()
		m.out("route %s rolled back -> gen %d\n", fields[2], routes[fields[2]])
	case "acquire":
		if len(fields) < 3 {
			return fmt.Errorf("usage: route acquire <name>")
		}
		g, err := m.mgr.AcquireRoute(fields[2])
		if err != nil {
			return err
		}
		m.mu.Lock()
		m.routeHeld[fields[2]] = g.ID
		m.mu.Unlock()
		m.out("acquire route %s: gen %d refs=%d\n", fields[2], g.ID, g.Refs())
	case "release":
		if len(fields) < 3 {
			return fmt.Errorf("usage: route release <name>")
		}
		m.mu.Lock()
		id, ok := m.routeHeld[fields[2]]
		m.mu.Unlock()
		if !ok {
			return fmt.Errorf("route %q has no acquired reference", fields[2])
		}
		cg, err := m.gen(id)
		if err != nil {
			return err
		}
		m.mgr.Release(cg.gen)
		m.mu.Lock()
		delete(m.routeHeld, fields[2])
		m.mu.Unlock()
		m.out("release route %s: gen %d refs=%d\n", fields[2], id, cg.gen.Refs())
	case "run":
		if len(fields) < 3 {
			return fmt.Errorf("usage: route run <name>")
		}
		id, ok := m.mgr.Routes()[fields[2]]
		if !ok {
			return fmt.Errorf("route %q not found", fields[2])
		}
		cg, err := m.gen(id)
		if err != nil {
			return err
		}
		if cg.unmapped {
			return fmt.Errorf("generation %d is unmapped", id)
		}
		run, err := m.startModule(cg)
		if err != nil {
			return err
		}
		if m.getTUI() != nil {
			m.out("run route %s -> gen %d: started %s (running in background - result prints when it finishes)\n", fields[2], id, cg.entryName)
			route := fields[2]
			go func(route string, id uint64, entry string, run *moduleRun) {
				<-run.done
				if run.err != nil {
					m.out("error: gen %d (%s): %v\n", id, entry, run.err)
					return
				}
				m.out("run route %s -> gen %d: %s()%s\n", route, id, entry, entryResultSuffix(entry, run.result))
			}(route, id, cg.entryName, run)
			return nil
		}
		m.prepareWait(cg)
		<-run.done
		if run.err != nil {
			return fmt.Errorf("gen %d (%s): %v", id, cg.entryName, run.err)
		}
		m.out("run route %s -> gen %d: %s()%s\n", fields[2], id, cg.entryName, entryResultSuffix(cg.entryName, run.result))
	default:
		return fmt.Errorf("unknown route subcommand %q", sub)
	}
	return nil
}

func stateString(s GenerationState) string {
	switch s {
	case GenReady:
		return "Ready"
	case GenActive:
		return "Active"
	case GenDraining:
		return "Draining"
	case GenRetired:
		return "Retired"
	}
	return fmt.Sprintf("state(%d)", s)
}
