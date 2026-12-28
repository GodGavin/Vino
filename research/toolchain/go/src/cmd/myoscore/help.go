// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package myoscore

import (
	"fmt"
	"sort"
	"strings"
)

// helpOverview is the text of "help": a short guide to the console, the
// full-screen TUI controls and the command index. "help <command>" prints a
// detailed page for one command or topic.
const helpOverview = `▸ Vino / MyOS module console - quick guide
  Modules run by their own code: a module that keeps running keeps running; one that
  returns is finished. The host never changes module behaviour; it only maps images,
  starts modules, isolates faults and gives every module its own terminal.

▸ Screen (full-screen console, on a terminal)
  0 console   management commands and their results (left column; full width when narrow)
  1 mod95     one pane per module: its own stdout/stderr, its own stdin, its own scroll
  Tabs: click a tab to focus that pane; the active tab is highlighted.
  Badges: ◉ running   ✔ exited N   ✖ error   ◦ idle   ◌ unmapped   ▸ typing, ▴ N = scrolled up N rows.
  Small terminals stack the console above the module panes automatically.
  The footer always shows which pane gets your keys (also in the header: keyboard ▸ ...).

▸ Mouse
  click a pane or tab      focus it (keys then go there)
  drag inside a pane       select text (highlighted); releasing copies the selection to the clipboard
  drag a divider           resize panes: console|modules divider, or between two module panes
  double-click a pane      zoom it to the whole body; double-click again (or Esc / click another) restores
  wheel over a pane        scroll that pane's history (title shows ▴ N while scrolled up)

▸ Copy / paste
  drag to select           select text in the console or any module pane; on release it is copied
  Ctrl+Insert              copy the selection (or the whole visible text of the focused pane)
  Ctrl+Shift+C             same as Ctrl+Insert (on terminals that deliver it; Ctrl+Insert always works)
  Ctrl+V / Shift+Insert    paste into the console input line, or into the focused module's stdin
  Pasting into the console turns line breaks into spaces; pasting into a module pane sends the
  text (with line breaks) to that module's stdin. On Linux/macOS copy uses OSC 52 and paste
  comes from the terminal's bracketed paste; unknown terminals simply ignore the escape.

▸ Keyboard
  Tab (console, while typing)  complete the word at the cursor: command names, image/file paths
                               (load/update), help commands/topics, focus targets. Ambiguous
                               matches fill the common prefix and are listed in the console log.
  Tab (empty console / module pane)  cycle to the next pane; Shift+Tab cycles backwards;
                               Ctrl+] also cycles from anywhere. Clicking works too.
  Esc                      drop the text selection, or restore the split layout when a pane is zoomed
  Console focused:  type a command, Enter runs it; Up/Down = history; Left/Right/Home/End = move the
                    cursor; Backspace/Delete = edit; Ctrl+C clears the line; Ctrl+L clears the log;
                    Ctrl+D on an empty line exits; PageUp/PageDown scroll the log.
  Module focused:   keys go ONLY to that module's stdin (arrows and Ctrl+C are passed through);
                    Enter sends a newline; Ctrl+D closes its stdin (the module reads EOF);
                    PageUp/PageDown scroll its output.
  Line mode (piped stdin or 'ctl <script>'): management output is plain, each module's output is
  prefixed '[gen N]'; feed a module's stdin with 'input <id> <text...>', close it with 'eof <id>'.

▸ Commands (type 'help <command>' for a detailed page)
  load <image>             map a module image as a new generation (Ready, not running)
  update <image>           map a new generation and make it the default route
  activate <id> / switch   make a generation the default route
  rollback                 switch the default route back to the previous generation
  start [id]               run the entry in its own goroutine and return immediately
  run [id]                 start + wait: run the entry to completion and print its result
  wait [id]                wait for a started (or last) run of a generation to finish
  input <id> <text...>     send one line to that module's stdin
  eof <id>                 close that module's stdin (it reads EOF)
  list                     generations: id, entry, state, refs, run state, flags
  status                   current/previous generation, named routes, held generations
  acquire [id] / release   add or remove a caller reference on a generation
  drain <id>               wait until a Draining/Retired generation has zero references
  retire <id>              retire a generation (needs Draining, refs=0, not current/routed)
  hold <id> / drop <id>    register or remove a hidden host uintptr reference
  unload <id>              physically unmap a Retired, unreferenced generation
  route <sub> ...          named routes: list | set | switch | rollback | acquire | release | run
  call <id> <sym> [a] [b]  call any function symbol in a module generation (e.g. myos/mod85.Type)
  focus <gen|console>      move the keyboard focus (same as clicking a pane or tab)
  clear / cls              clear the console log (same as Ctrl+L)
  echo <text>              print text to the console log
  sleep <ms>               pause the command loop for a while
  help [command|topic]     this guide, or details for one command or topic
  quit / exit              leave the console (the host exits)

▸ Image paths: load/update accept absolute paths, paths relative to the current directory, paths
  relative to the repository root, and bare names like 'mod98' or 'mod98-meta.myx' (looked up in
  research/proto/build). Tab completes them; 'load' + Tab lists available images.

▸ Topics: keys, mouse, layout, io, modules, routes, refs, unload, copy, complete, faults, help
▸ Demo scripts: research/verify/module-ctl-demo.txt (15-step management demo),
  research/verify/module-ctl-output-demo.txt (I/O separation and fault isolation demo).
`

// helpPages holds the detailed page for every command and topic.
var helpPages = map[string]string{
	"load": `▸ load - map a module image as a new generation
  usage:   load <image>
  Maps the .myx image, validates its manifest/ABI/relocations and registers a new
  generation in state Ready. Nothing executes yet.
  <image> can be:
    * a bare name:  load mod98          (also mod98-meta.myx; looked up in research/proto/build)
    * a path relative to the current directory:  load images/mod98-meta.myx
    * a path relative to the repository root:    load research/proto/build/mod98-meta.myx
    * an absolute path
  Press Tab after 'load ' to list and complete the available images; paths are completed too.
  The new generation becomes the current default route only if it is the first one; use
  'update' or 'activate' to switch, then 'start' / 'run' to execute it.
  A missing or bad image is reported as an error in the console - it never crashes the host.
  example: load mod98
           load mod98  ->  start 1  ->  click gen 1's pane and type
           load research/proto/build/mod95-meta.myx
`,
	"update": `▸ update - map a new generation and make it the default route
  usage:   update <image>
  Same as load (same path rules and Tab completion), then switches the default route to
  the new generation. Existing generations stay loaded (run them by id, or retire them
  later). Does not run the new generation; use 'run' / 'start' afterwards.
  example: load mod79a  ->  run  ->  update mod79b  ->  run   (runs the new default)
`,
	"activate": `▸ activate / switch - make a generation the default route
  usage:   activate <id>        switch <id>
  Points the default route at generation <id>; 'rollback' remembers the previous
  target. The old default becomes Draining when nothing else uses it.
  example: activate 2   ->  run    (runs gen 2's entry)
`,
	"rollback": `▸ rollback - switch the default route back to the previous generation
  usage:   rollback
  Swaps current and previous. 'run' afterwards runs the restored generation.
  example: activate 2  ->  rollback  ->  list   (gen 1 is current again)
`,
	"start": `▸ start - run a module entry in its own goroutine
  usage:   start [id]        (default: the current generation)
  Calls the generation's entry in a new goroutine and returns immediately. The module
  keeps running for as long as its own code wants (waiting on stdin, looping, ...);
  the host does not alter or stop it. Its stdout/stderr appear in its own pane (line
  mode: lines prefixed [gen N]), its stdin is the pane you focus (or 'input').
  When the entry returns/panics/os.Exit()s, the console prints "gen N (...) finished"
  and the pane badge becomes ✔/✖. Faults never take the host down.
  example: load mod98  ->  start 1  ->  click the gen 1 pane and type hello
`,
	"run": `▸ run - start a generation and wait for it to finish
  usage:   run [id]        (default: the current generation)
  In line mode (ctl/script/piped stdin) 'run' starts the module and waits for it:
  a module that reads stdin has its stdin closed (EOF) first so it finishes instead of
  deadlocking. Prints: run gen N: <entry>() = <result>  or an error line.
  In the full-screen console 'run' does NOT block the command line: it starts the
  module and prints "run gen N: started ... (running in background)"; the result line
  "run gen N: <entry>() = <result>" is printed when the module finishes. This keeps
  the console usable for a module that waits on stdin (e.g. mod98): click its pane and
  type, or press Ctrl+D there (EOF), or run 'eof N'; 'wait N' reports whether it is
  still running. For a one-shot module the result appears immediately.
  example: load mod95  ->  run 1   (one-shot: result prints right away)
           load mod98  ->  run 1  ->  click its pane, type hello, Ctrl+D  ->  result 42
`,
	"wait": `▸ wait - wait for a started run to finish
  usage:   wait [id]        (default: the current generation)
  Waits for the generation's current (or last) run and prints its result:
  "wait gen N: <entry>() = <result>", or an error line for a panic/exit request.
  In line mode a still-open module stdin is closed (EOF) before waiting, so a module
  that reads stdin cannot deadlock the script.
  In the full-screen console 'wait' never blocks the command line: if the module is
  still running it prints a hint (focus its pane and press Ctrl+D / run 'eof N'); once
  it has finished, 'wait N' prints its result.
  example: start 1  ->  input 1 hello  ->  eof 1  ->  wait 1
`,
	"input": `▸ input - send one line to a module's stdin
  usage:   input <generation-id> <text...>
  Appends <text> plus a newline to the module's own stdin queue (the module reads it
  from os.Stdin just like typed input). In the full-screen console you can
  alternatively click the module's pane and type (or paste) directly; both feed the
  same stdin.
  example: input 2 hello world
           -> module reading stdin sees "hello world\n"
`,
	"eof": `▸ eof - close a module's stdin (send EOF)
  usage:   eof <generation-id>
  After the queued input is consumed, reads from the module's os.Stdin return EOF.
  A module that reads until EOF (like mod98) then returns and its run finishes.
  In the full-screen console, focusing the module pane and pressing Ctrl+D does the same.
  example: input 2 bye  ->  eof 2  ->  wait 2
`,
	"list": `▸ list - show all generations
  usage:   list
  Columns: id, entry, state (Ready/Active/Draining/Retired), refs, run state
  (running / exited=N / error / -), and flags (current, route:<name>, held, unmapped).
  example: list
`,
	"status": `▸ status - show the manager's routing state
  usage:   status
  Prints current and previous generation, all named routes and which generations are
  held (hidden host uintptr references).
`,
	"acquire": `▸ acquire / release - caller reference counting
  usage:   acquire [id]        release [id]     (default: the current generation)
  A generation with references cannot be retired ("error: generation busy"). Release
  drops one reference. 'route acquire <name>' / 'route release <name>' take a
  reference through a named route instead.
  example: acquire 1  ->  retire 1   (error: generation busy)  ->  release 1  ->  retire 1
`,
	"drain": `▸ drain - wait for references to drain
  usage:   drain <generation-id>
  Waits until a Draining (or Retired) generation has zero references, then prints
  "drained gen N: refs=0". Use after releasing the last caller reference.
  It fails with an explanation if the generation is still Active (the current default
  route) or Ready: switch the default route away first. When refs are already 0 you
  can go straight to 'retire'.
`,
	"retire": `▸ retire - retire a generation
  usage:   retire <generation-id>
  Marks the generation Retired so its mapping may be unmapped later. Requirements:
  state Draining, refs=0, not the current generation, not used by any named route,
  and not held by a host reference.
  If it is still the current default route ('Active'), switch to another generation
  first ('switch <other-id>', or 'load <image>' then 'switch <new-id>'). A 'Ready'
  generation (loaded but never current) must be made current once and then switched
  away, or just retire a generation that is already Draining.
  Errors: "generation busy" (references remain) or a message saying which state
  blocked the retire.
  example: switch 2  ->  retire 1  ->  unload 1
`,
	"hold": `▸ hold / drop - hidden host uintptr reference (for demos)
  usage:   hold <generation-id>      drop <generation-id>
  Registers/removes a raw host-side uintptr pointing into the generation's mapping.
  While held, 'unload' must refuse ("module still has references") even after
  retirement: the runtime cannot prove the reference is gone. 'drop' then allows
  physical unload. This demonstrates the conservative safety rule of physical unload.
`,
	"unload": `▸ unload - physically unmap a Retired generation
  usage:   unload <generation-id>
  Requirements: the generation is Retired, no references, no running module goroutine,
  no host globals/heap pointing into its mapping. On success prints
  "unload gen N: ok (mapping released)"; otherwise the mapping is restored and an
  error explains why (the console adds a hint about what to do next).
  Getting there:
    1. switch the default route away from the generation (it becomes Draining);
    2. let its module finish if it is running ('eof <id>' / Ctrl+D in its pane, or wait);
    3. retire it ('retire <id>');    4. unload it ('unload <id>').
  Unrelated modules are independent: you can load mod95 and mod98, use both, and
  unload either one (after retiring it) while the other stays loaded and running.
  Generations of the SAME module (hot-update family, e.g. mod79a -> mod79b) share
  canonical Go types/itabs owned by the earliest generation that introduced them, so
  a newer generation can hold pointers into an older one: unload such a family from
  newest to oldest (retire+unload the newer generation first).
  example: load mod95  ->  load mod98  ->  activate 1  ->  run 1  ->  switch 2
           ->  retire 1  ->  unload 1     (gen 2 may stay loaded/running)
`,
	"route": `▸ route - named routes
  usage:   route list
           route set <name> <generation-id>      (alias: route switch)
           route rollback <name>
           route acquire <name> / route release <name>
           route run <name>
  Named routes let several generations serve different roles at once (e.g. api/admin).
  'route run <name>' starts and waits for the routed generation's entry.
  example: route set api 3  ->  route set admin 4  ->  route list  ->  route run api
`,
	"call": `▸ call - call any function symbol in a module
  usage:   call <generation-id> <symbol> [a] [b]
  Resolves <symbol> (for example myos/mod85.Type) and calls it with two integer
  arguments, printing the integer result. Useful to inspect module types/itabs and to
  show that a retained mapping is still callable after a refused unload.
  example: call 5 myos/mod85.Type(0,0)
`,
	"focus": `▸ focus - move the keyboard focus
  usage:   focus <generation-id>      focus console
  Same as clicking that pane or its tab: subsequent keys go to the console command line
  or to that module's stdin. In line mode there is no focus; the command reports that.
  example: focus 2  ->  type hello + Enter   (goes to gen 2's stdin)
`,
	"clear": `▸ clear / cls - clear the console log
  usage:   clear        cls
  Empties the management console pane (scrollback, command history stays available with
  Up/Down). Ctrl+L does the same while the console has focus. Module panes keep their
  own output; use 'clear' only affects the console. In line mode the script log is the
  process output and is not erased.
`,
	"echo": `▸ echo - print text to the console log
  usage:   echo <text...>
  Prints the text as a management-console line (useful to separate demo sections in
  scripts). It never reaches any module.
`,
	"sleep": `▸ sleep - pause the command loop
  usage:   sleep <milliseconds>
  Sleeps before the next command (handy in scripts/demos to watch a running module).
`,
	"quit": `▸ quit / exit - leave the console
  usage:   quit        exit
  Ends the management session; the host exits because it decided to (not because a
  module finished). In the full-screen console, Ctrl+D on an empty command line does
  the same. Modules still running simply end with the process.
  Line mode also exits at end of script / stdin EOF.
`,
	"help": `▸ help - full guide and per-command pages
  usage:   help              this overview (screen, mouse, clipboard, keyboard, command index)
           help <command>    detailed page for one command (e.g. help input)
           help <topic>      keys, mouse, layout, io, modules, routes, refs, unload, copy, complete, faults
`,
	"keys": `▸ topic: keyboard reference
  global       Tab in a module pane (or empty console) cycles panes; Shift+Tab / Ctrl+] cycle from anywhere
               Esc drops the selection, or restores a zoomed pane
  console      typing + Tab completes commands / image paths / help topics / focus targets
               Enter run • Up/Down history • Left/Right/Home/End cursor • Backspace/Delete edit
               Ctrl+C clear line • Ctrl+L clear log • Ctrl+D (empty line) exit
               Ctrl+V / Shift+Insert paste • Ctrl+Insert / Ctrl+Shift+C copy selection (or pane text)
               PageUp/PageDown scroll the console log
  module pane  all printable keys + arrows + Ctrl+C go to that module's stdin
               Enter sends a newline • Ctrl+D closes its stdin (EOF) • Tab switches pane
               Ctrl+V / Shift+Insert paste into that module's stdin • PageUp/PageDown scroll its output
  line mode    no keys; use input/eof/start/wait and script commands
`,
	"mouse": `▸ topic: mouse reference
  click a pane or tab      focus it; the focused pane gets a highlighted border + ▸ typing
  click a tab              same as clicking the pane (tabs also work for zoomed panes)
  drag inside a pane       select text between two cells (reverse-blue highlight); releasing copies
                           the selection to the clipboard and shows "copied N chars" in the footer
  double-click a pane/tab  zoom that pane to the whole body; double-click again to restore
  drag the divider         between console and modules: change the console width (or height
                           in the stacked layout); between two module panes: change their heights
  wheel over a pane        scroll that pane's history up/down; ▴ N in the title shows the offset
  For scripts/pipes (line mode) mouse events do not exist; use input/eof and start/wait.
`,
	"copy": `▸ topic: copying and pasting
  Select with the mouse: press inside the console log or a module pane and drag; the selected
  cells are highlighted. Releasing the button copies the selected text to the system clipboard
  (Windows clipboard; on Linux/macOS via OSC 52) and the footer shows "copied N chars".
  Esc or any key/click clears the highlight.
  Keyboard:
    Ctrl+Insert  or Ctrl+Shift+C    copy the selection; with no selection, copy the visible
                                    text of the focused pane (console log or module output)
    Ctrl+V       or Shift+Insert    paste: into the console input line (line breaks become
                                    spaces) when the console is focused, or into the focused
                                    module's stdin (line breaks preserved) when a module pane is focused
  On Windows the key handling uses the console's raw key events, so copy/paste work without
  QuickEdit. On Linux/macOS copy uses the OSC 52 terminal escape and paste is delivered by the
  terminal's bracketed paste (mode 2004). Terminals that do not support OSC 52 ignore the copy.
`,
	"complete": `▸ topic: Tab completion
  In the console (while the input line is not empty) Tab completes the word at the cursor:
    * first word       command names: lo<Tab> -> load ; un<Tab> -> unload
    * load/update      image and file paths: mod<Tab> lists images like mod95-meta.myx;
                       research/proto/b<Tab> -> research/proto/build/ ; load <Tab> lists all images
                       (bare names, paths relative to the current directory or the repository
                       root, and directory names are all completed)
    * help             command and topic names: help un<Tab> -> help unload
    * focus            'console' and generation ids
  One match is inserted completely (plus a space for files/commands). Several matches fill the
  longest common prefix and are listed as a "• ..." hint line in the console log; keep typing to
  narrow, or press Tab again. Tab on an empty console line (or inside a module pane) cycles panes
  instead; Shift+Tab / Ctrl+] always cycle.
`,
	"layout": `▸ topic: layout
  Wide terminals (>= 88 columns): console on the left, module panes stacked on the right.
  Narrow terminals: console on top, module panes below. Empty console shows a welcome card.
  Badges: ◉ running • ✔ exited N • ✖ error • ◦ idle • ◌ unmapped; ▸ typing on the focused pane.
  If there are more modules than fit, extra panes are hidden behind a "+N more" row; focus
  them via their tab or by zooming.
`,
	"io": `▸ topic: module I/O isolation
  Every generation has its own virtual terminal: its own stdin queue and its own output log.
  * Module writes to os.Stdout/os.Stderr only appear in its own pane (line mode: [gen N] prefix).
  * Management console output only appears in the console pane.
  * Keys go only to the focused pane: console -> command line; module pane -> that module's stdin.
  * Modules can run concurrently, each waiting on its own input, without affecting each other.
  Goroutines created by a module inherit its virtual terminal.
  Files the module opens itself (os.Open, net, ...) are normal OS files, not routed.
`,
	"modules": `▸ topic: module run semantics
  start/run invoke the module entry on its own goroutine; the host never changes what the
  module does. A module that loops or reads stdin keeps running; one that returns is done.
  os.Exit(code) in a module is intercepted and reported:
  "module requested exit (code N): ignored" (the host keeps running).
  A module panic is contained as "module panic: ...".
  A running module cannot be physically unloaded (its goroutine still references the
  mapping); let it finish (e.g. 'eof <id>' or Ctrl+D in its pane) and unload afterwards.
`,
	"routes": `▸ topic: named routes
  Routes point names at generations so several versions can serve different roles:
  route set api 3 • route set admin 4 • route run api • route rollback api.
  'route acquire/release' hold a reference through the route. 'rollback' (no args)
  rolls back the default route.
`,
	"refs": `▸ topic: references, drain, retire
  acquire adds a caller reference; 'retire' requires refs=0 (else "error: generation busy").
  'drain' waits for refs to reach 0. 'release' drops a reference. References protect a
  generation from retirement while someone is still using it.
  retire also requires the generation to be Draining and neither current nor routed:
  switch the default route away first. A Ready generation must be made current once and
  then switched away before it can become Draining.
`,
	"faults": `▸ topic: fault containment
  * Module calls os.Exit: intercepted, reported as an error for that generation only.
  * Module panics: recovered by the host, reported as "module panic: ...".
  * Module blocks forever: only that module waits; the console and other modules keep working.
  * Bad image path / bad image: reported as an error in the console; the host keeps running.
  * Run 'ctl research/verify/module-ctl-output-demo.txt' to see mod95/mod98/mod96/mod97 in action.
`,
}

// printHelp writes the overview or a detailed page to the console.
func (m *Manager) printHelp(topic string) error {
	topic = strings.ToLower(strings.TrimSpace(topic))
	text := helpOverview
	if topic != "" {
		page, ok := helpPages[topic]
		if !ok {
			names := make([]string, 0, len(helpPages))
			for k := range helpPages {
				names = append(names, k)
			}
			sort.Strings(names)
			return fmt.Errorf("unknown help topic %q (try help; topics: %s)", topic, strings.Join(names, ", "))
		}
		text = page
	}
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		m.out("%s\n", line)
	}
	return nil
}
