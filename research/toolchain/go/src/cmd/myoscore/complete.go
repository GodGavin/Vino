// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package myoscore

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// searchRoots lists directories used to find images and complete paths: the
// current directory and its ancestors, then the executable's directory and its
// ancestors. This lets commands like `load mod98` or
// `load research/proto/build/mod98-meta.myx` work from any directory inside
// the repository (for example research/verify/bin).
func searchRoots() []string {
	seen := map[string]bool{}
	var roots []string
	add := func(dir string) {
		if dir == "" {
			return
		}
		dir = filepath.Clean(dir)
		for i := 0; i < 10; i++ {
			if !seen[dir] {
				seen[dir] = true
				roots = append(roots, dir)
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	if wd, err := os.Getwd(); err == nil {
		add(wd)
	}
	if exe, err := os.Executable(); err == nil {
		add(filepath.Dir(exe))
	}
	return roots
}

// imageSearchRoots returns the repository roots that contain
// research/proto/build, and the build directories themselves.
func imageSearchRoots() (parents, builds []string) {
	for _, r := range searchRoots() {
		b := filepath.Join(r, "research", "proto", "build")
		if st, err := os.Stat(b); err == nil && st.IsDir() {
			parents = append(parents, r)
			builds = append(builds, b)
		}
	}
	return parents, builds
}

// resolveImagePath turns a user-supplied image path into a path that exists on
// disk. It accepts absolute paths, paths relative to the current directory,
// paths relative to the repository root, and bare image names (looked up in
// research/proto/build, with or without the -meta.myx suffix). When nothing
// exists the original string is returned so the loader can report the error.
func resolveImagePath(p string) string {
	p = strings.TrimSpace(p)
	p = strings.Trim(p, "\"'")
	if p == "" {
		return p
	}
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return p
	}
	parents, builds := imageSearchRoots()
	slashed := strings.ReplaceAll(p, "\\", "/")
	exists := func(c string) (string, bool) {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, true
		}
		return "", false
	}
	if !strings.Contains(slashed, "/") {
		// Bare name: image build directories first (with and without the
		// -meta.myx suffix), then the repository root / cwd entries.
		for _, b := range builds {
			for _, name := range []string{p, p + "-meta.myx"} {
				if c, ok := exists(filepath.Join(b, name)); ok {
					return c
				}
			}
		}
		for _, r := range parents {
			if c, ok := exists(filepath.Join(r, p)); ok {
				return c
			}
			if c, ok := exists(filepath.Join(r, p+"-meta.myx")); ok {
				return c
			}
		}
		return p
	}
	for _, r := range parents {
		if c, ok := exists(filepath.Join(r, filepath.FromSlash(slashed))); ok {
			return c
		}
		// Also accept a path that only differs in its leading directories:
		// `<anything>/<image>.myx` resolves the base name in the build dir.
		if c, ok := exists(filepath.Join(r, "research", "proto", "build", filepath.Base(filepath.FromSlash(slashed)))); ok {
			return c
		}
	}
	return p
}

// consoleCommands is the command vocabulary used for Tab completion.
var consoleCommands = []string{
	"load", "update", "activate", "switch", "rollback", "start", "run", "wait",
	"input", "eof", "list", "status", "acquire", "release", "drain", "retire",
	"hold", "drop", "unload", "route", "call", "focus", "deps", "echo", "sleep", "help",
	"clear", "cls", "quit", "exit",
}

func completeCommands(prefix string) []string {
	var out []string
	for _, c := range consoleCommands {
		if strings.HasPrefix(c, prefix) {
			out = append(out, c)
		}
	}
	return out
}

func completeHelp(prefix string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if s == "?" || seen[s] || !strings.HasPrefix(s, prefix) {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	for k := range helpPages {
		add(k)
	}
	add("help")
	sort.Strings(out)
	return out
}

func completeFocus(prefix string, order []uint64) []string {
	var out []string
	if strings.HasPrefix("console", prefix) {
		out = append(out, "console")
	}
	for _, id := range order {
		s := strconv.FormatUint(id, 10)
		if strings.HasPrefix(s, prefix) {
			out = append(out, s)
		}
	}
	return out
}

// completeImagePaths completes an image/file argument for load/update.
func completeImagePaths(prefix string) []string {
	prefix = strings.ReplaceAll(prefix, "\\", "/")
	prefix = strings.Trim(prefix, "\"'")
	parents, builds := imageSearchRoots()
	seen := map[string]bool{}
	var out []string
	add := func(tok string) {
		if tok != "" && !seen[tok] {
			seen[tok] = true
			out = append(out, tok)
		}
	}
	scan := func(dir, tokPrefix, basePrefix string) {
		ents, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range ents {
			name := e.Name()
			if !strings.HasPrefix(name, basePrefix) {
				continue
			}
			tok := tokPrefix + name
			if e.IsDir() {
				tok += "/"
			}
			add(tok)
		}
	}
	if prefix == "" {
		// `load <Tab>`: offer the available images.
		for _, b := range builds {
			scan(b, "", "")
		}
		return out
	}
	if i := strings.LastIndexAny(prefix, "/"); i >= 0 {
		dirPart, basePart := prefix[:i+1], prefix[i+1:]
		scan(filepath.FromSlash(dirPart), dirPart, basePart)
		for _, r := range parents {
			scan(filepath.Join(r, filepath.FromSlash(dirPart)), dirPart, basePart)
		}
		return out
	}
	// Bare name: cwd entries, repository top level, and the image build dirs.
	scan(".", "", prefix)
	for _, r := range parents {
		scan(r, "", prefix)
	}
	for _, b := range builds {
		scan(b, "", prefix)
	}
	return out
}

// completeConsole completes the token under the console cursor (commands,
// image/file paths, help topics, focus targets) and shows ambiguous candidates
// as a hint line in the console log.
func (t *tuiState) completeConsole() {
	t.mu.Lock()
	in := append([]rune(nil), t.input...)
	cur := t.cursor
	t.mu.Unlock()
	if cur > len(in) {
		cur = len(in)
	}
	start := cur
	for start > 0 && in[start-1] != ' ' && in[start-1] != '\t' {
		start--
	}
	prefix := string(in[start:cur])
	before := strings.Fields(string(in[:start]))
	var cands []string
	if len(before) == 0 {
		cands = completeCommands(prefix)
	} else {
		switch before[0] {
		case "load", "update":
			cands = completeImagePaths(prefix)
		case "help", "?":
			if len(before) == 1 {
				cands = completeHelp(prefix)
			}
		case "focus":
			if len(before) == 1 {
				cands = completeFocus(prefix, t.m.orderSnapshot())
			}
		}
	}
	if len(cands) == 0 {
		t.setNotice("no completions")
		return
	}
	sort.Strings(cands)
	uniq := cands[:0]
	for _, c := range cands {
		if len(uniq) == 0 || uniq[len(uniq)-1] != c {
			uniq = append(uniq, c)
		}
	}
	cands = uniq
	lcp := cands[0]
	for _, c := range cands[1:] {
		n := 0
		for n < len(lcp) && n < len(c) && lcp[n] == c[n] {
			n++
		}
		lcp = lcp[:n]
	}
	fill := lcp
	addSpace := false
	if len(cands) == 1 {
		fill = cands[0]
		if !strings.HasSuffix(fill, "/") {
			addSpace = true
		}
	}
	newTok := []rune(fill)
	ni := make([]rune, 0, len(in)+len(newTok)+1)
	ni = append(ni, in[:start]...)
	ni = append(ni, newTok...)
	if addSpace {
		ni = append(ni, ' ')
	}
	ni = append(ni, in[cur:]...)
	newCur := start + len(newTok)
	if addSpace {
		newCur++
	}
	t.mu.Lock()
	t.input = ni
	t.cursor = newCur
	t.consoleScroll = 0
	t.mu.Unlock()
	t.notifyRender()
	if len(cands) > 1 {
		show := cands
		more := ""
		if len(show) > 14 {
			more = fmt.Sprintf("  ... (+%d more)", len(show)-14)
			show = show[:14]
		}
		t.appendConsoleBytes([]byte("• " + strings.Join(show, "  ") + more + "\n"))
		t.setNotice(fmt.Sprintf("%d completions - keep typing to narrow, Tab fills common prefix", len(cands)))
	}
}
