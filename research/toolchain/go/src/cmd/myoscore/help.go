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

▸ Mouse
  click a pane or tab      focus it (keys then go there)
  drag a divider           resize panes: console|modules divider, or between two module panes
  double-click a pane      zoom it to the whole body; double-click again (or Esc / click another) restores
  wheel over a pane        scroll that pane's history (title shows ▴ N while scrolled up)

▸ Keyboard
  Tab / Shift+Tab          cycle focus: console -> gen1 -> gen2 -> ... -> console (Ctrl+] also works)
  Esc                      restore the split layout when a pane is zoomed
  Console focused:  type a command, Enter runs it; Up/Down = history; Left/Right/Home/End = move the
                    cursor; Backspace/Delete = edit; Ctrl+C clears the line; Ctrl+L clears the log;
                    Ctrl+D on an empty line exits; PageUp/PageDown scroll the log.
  Module focused:   keys go ONLY to that module's stdin (arrows and Ctrl+C are passed through);
                    Enter sends a newline; Ctrl+D closes its stdin (the module reads EOF);
                    PageUp/PageDown scroll its output.
  Line mode (piped stdin or 'ctl <script>'): management output is plain, each module's output is
  prefixed '[gen N]'; feed a module's stdin with 'input <id> <text...>', close it with 'eof <id>'.

▸ Commands (type 'help <command>' for a detailed page)
  load <image.myx>         map a module image as a new generation (Ready, not running)
  update <image.myx>       map a new generation and make it the default route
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
  echo <text>              print text to the console log
  sleep <ms>               pause the command loop for a while
  help [command|topic]     this guide, or details for one command or topic
  quit / exit              leave the console (the host exits)

▸ Topics: keys, mouse, layout, io, modules, routes, refs, unload, faults, help
▸ Demo scripts: research/verify/module-ctl-demo.txt (15-step management demo),
  research/verify/module-ctl-output-demo.txt (I/O separation and fault isolation demo).
`

// helpPages holds the detailed page for every command and topic.
var helpPages = map[string]string{
	"load": `▸ load - map a module image as a new generation
  usage:   load <image.myx>
  Maps the .myx image, validates its manifest/ABI/relocations and registers a new
  generation in state Ready. Nothing executes yet. The path is relative to the
  loader's working directory (run from the repository root for the demo images).
  The new generation becomes the current default route only if it is the first one;
  use 'update' or 'activate' to switch, then 'start' / 'run' to execute it.
  example: load research/proto/build/mod98-meta.myx
           -> gen 1 loaded: myos/mod98.Run   ->  start 1  ->  click gen 1's pane and type
`,
	"update": `▸ update - map a new generation and make it the default route
  usage:   update <image.myx>
  Same as load, then switches the default route to the new generation. Existing
  generations stay loaded (run them by id, or retire them later). Does not run the
  new generation; use 'run' / 'start' afterwards.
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
  example: load mod98-meta.myx  ->  start 1  ->  click the gen 1 pane and type hello
`,
	"run": `▸ run - start a generation and wait for it to finish
  usage:   run [id]        (default: the current generation)
  Equivalent to 'start' followed by 'wait'. Best for one-shot modules (an entry that
  returns). For a module that keeps running (e.g. mod98 reading stdin), use 'start'
  and 'input'/'eof' (or its pane) instead of 'run'.
  Prints: run gen N: <entry>() = <result>    or   error: gen N (<entry>): <reason>
  example: load mod95-meta.myx  ->  run 1   (prints the module output + result 42)
`,
	"wait": `▸ wait - wait for a started run to finish
  usage:   wait [id]        (default: the current generation)
  Waits for the generation's current (or last) run and prints its result:
  "wait gen N: <entry>() = <result>", or an error line for a panic/exit request.
  example: start 1  ->  input 1 hello  ->  eof 1  ->  wait 1
`,
	"input": `▸ input - send one line to a module's stdin
  usage:   input <generation-id> <text...>
  Appends <text> plus a newline to the module's own stdin queue (the module reads it
  from os.Stdin just like typed input). In the full-screen console you can
  alternatively click the module's pane and type directly; both feed the same stdin.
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
`,
	"retire": `▸ retire - retire a generation
  usage:   retire <generation-id>
  Marks the generation Retired so its mapping may be unmapped later. Requirements:
  state Draining, refs=0, not the current generation, not used by any named route,
  and not held by a host reference. Errors: "generation busy" (references remain) or
  "invalid generation state".
  example: switch 3  ->  retire 2  ->  unload 2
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
  error explains why ("unload refused: ..."). Unload never kills running code: a module
  still executing makes unload refuse, so let it finish first ('eof' / its own return).
  example: retire 2  ->  unload 2  ->  list   (gen 2 shows unmapped)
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
  usage:   help              this overview (screen, mouse, keyboard, command index)
           help <command>    detailed page for one command (e.g. help input)
           help <topic>      keys, mouse, layout, io, modules, routes, refs, unload, faults
`,
	"keys": `▸ topic: keyboard reference
  global       Tab / Shift+Tab cycle focus (Ctrl+] also cycles) • Esc restores a zoomed pane
  console      Enter run • Up/Down history • Left/Right/Home/End cursor • Backspace/Delete edit
               Ctrl+C clear line • Ctrl+L clear log • Ctrl+D (empty line) exit
               PageUp/PageDown scroll the console log
  module pane  all printable keys + arrows + Ctrl+C go to that module's stdin
               Enter sends a newline • Ctrl+D closes its stdin (EOF) • Tab switches pane
               PageUp/PageDown scroll its output
  line mode    no keys; use input/eof/start/wait and script commands
`,
	"mouse": `▸ topic: mouse reference
  click a pane or tab      focus it; the focused pane gets a highlighted border + ▸ typing
  click a tab              same as clicking the pane (tabs also work for zoomed panes)
  double-click a pane/tab  zoom that pane to the whole body; double-click again to restore
  drag the divider         between console and modules: change the console width (or height
                           in the stacked layout); between two module panes: change their heights
  wheel over a pane        scroll that pane's history up/down; ▴ N in the title shows the offset
  For scripts/pipes (line mode) mouse events do not exist; use input/eof and start/wait.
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
`,
	"faults": `▸ topic: fault containment
  * Module calls os.Exit: intercepted, reported as an error for that generation only.
  * Module panics: recovered by the host, reported as "module panic: ...".
  * Module blocks forever: only that module waits; the console and other modules keep working.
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
