// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package myoscore

import (
	"os"
	"strconv"
	"strings"
)

// TUI palette.
//
// A 256-color dark palette modelled on witr's TUI (github.com/pranshuparmar/witr):
// a purple brand badge, purple/blue accent borders and active tab, green for
// running/healthy, amber for exited/attention, red for errors, muted greys for
// chrome and hints. Colors are turned off when NO_COLOR is set
// (https://no-color.org) or TERM=dumb; bold/reverse video still marks the
// focused tab/pane then.
var tuiColors = func() bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	if os.Getenv("TERM") == "dumb" {
		return false
	}
	return true
}()

const (
	colReset = "\x1b[0m"
	colBold  = "\x1b[1m"
	colDim   = "\x1b[2m"
	colRev   = "\x1b[7m"
)

// 256-color palette indices (xterm).
const (
	pBrandBg  = 99  // #875fff  brand badge background (witr: #7D56F4)
	pBrandFg  = 231 // white on brand
	pAccentBg = 62  // #5f5fd7  active tab background (witr accent)
	pAccentFg = 231
	pAccent   = 111 // #87afff  focused border / prompt / keys
	pPurple   = 141 // #af87ff  console command echo, tabs accents
	pGreen    = 114 // #87d787  running
	pGreenBg  = 34  // #00af00  positive badge
	pAmber    = 222 // #ffdf87  exited / attention
	pRed      = 203 // #ff5f5f  errors
	pCyan     = 117 // #87d7ff  info / gen names
	pText     = 252 // #d0d0d0  body text
	pWhite    = 231
	pMuted    = 243 // #767676  hints, secondary text
	pDim      = 240 // #585858  borders of inactive panes
	pBarBg    = 235 // #262626  footer bar
	pTabBg    = 238 // #444444  inactive tab
	pTabFg    = 250 // #bcbcbc
	pPanelBg  = 234 // #1c1c1c  welcome card background
)

func fg256(n int) string {
	if !tuiColors {
		return ""
	}
	return "\x1b[38;5;" + strconv.Itoa(n) + "m"
}

func bg256(n int) string {
	if !tuiColors {
		return ""
	}
	return "\x1b[48;5;" + strconv.Itoa(n) + "m"
}

// style concatenates SGR sequences for foreground/background/attributes.
func style(fg, bg int, attrs ...string) string {
	var b strings.Builder
	for _, a := range attrs {
		if a == "b" {
			b.WriteString(colBold)
		} else if a == "r" {
			b.WriteString(colRev)
		}
	}
	if fg >= 0 {
		b.WriteString(fg256(fg))
	}
	if bg >= 0 {
		b.WriteString(bg256(bg))
	}
	return b.String()
}

// runeWidth returns the number of terminal cells r occupies. It follows the
// usual wcwidth rules for UTF-8 terminals: East Asian wide/fullwidth ranges and
// emoji are 2 cells, combining marks 0, everything else 1 (so ambiguous-width
// symbols are 1 cell, which is how Linux/macOS terminals and Windows conhost
// with a Latin font render them). The TUI chrome only uses glyphs that are
// narrow in both worlds (probed on Windows conhost: box drawing, block
// elements, ❯ ✔ ✖ ◉ ◦ ◌ ▴ ▾ • ▸ ✦ are all 1 cell, while ● ○ · — ↑ ↓ ▲ ▼ are
// 2 cells under a CJK console locale and are avoided).
func runeWidth(r rune) int {
	switch {
	case r < 0x20 || r == 0x7f:
		return 0
	case r < 0x7f:
		return 1
	case r >= 0x0300 && r <= 0x036F: // combining diacritics
		return 0
	case r >= 0x1100 && r <= 0x115F,
		r >= 0x2E80 && r <= 0x303E,
		r >= 0x3041 && r <= 0x33FF,
		r >= 0x3400 && r <= 0x4DBF,
		r >= 0x4E00 && r <= 0x9FFF,
		r >= 0xA000 && r <= 0xA4CF,
		r >= 0xAC00 && r <= 0xD7A3,
		r >= 0xF900 && r <= 0xFAFF,
		r >= 0xFE30 && r <= 0xFE4F,
		r >= 0xFF00 && r <= 0xFF60,
		r >= 0xFFE0 && r <= 0xFFE6,
		r >= 0x1F300 && r <= 0x1FAFF,
		r >= 0x20000 && r <= 0x3FFFD:
		return 2
	}
	return 1
}

// textWidth returns the display width of s in terminal cells.
func textWidth(s string) int {
	w := 0
	for _, r := range s {
		w += runeWidth(r)
	}
	return w
}

// truncateWidth truncates s so it occupies at most max cells.
func truncateWidth(s string, max int) string {
	if max <= 0 {
		return ""
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := runeWidth(r)
		if w+rw > max {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	return b.String()
}

// fit truncates s to at most n cells.
func fit(s string, n int) string { return truncateWidth(s, n) }

// tuiRow builds one screen row made of styled segments, tracking the plain
// cell width so bars and boxes align exactly.
type tuiRow struct {
	b     strings.Builder
	width int
}

func (r *tuiRow) add(sgr, text string) {
	if text == "" {
		return
	}
	r.b.WriteString(sgr)
	r.b.WriteString(text)
	r.b.WriteString(colReset)
	r.width += textWidth(text)
}

// fill pads the row with n spaces (no style reset beyond the given style).
func (r *tuiRow) fill(sgr string, n int) {
	if n <= 0 {
		return
	}
	r.b.WriteString(sgr)
	r.b.WriteString(strings.Repeat(" ", n))
	r.b.WriteString(colReset)
	r.width += n
}

// padTo pads the row to exactly cols cells with an unstyled space fill.
func (r *tuiRow) padTo(cols int) {
	r.fill("", cols-r.width)
}

// padToStyled pads to cols with the given style (e.g. a bar background).
func (r *tuiRow) padToStyled(cols int, sgr string) {
	r.fill(sgr, cols-r.width)
}

func (r *tuiRow) String() string { return r.b.String() }

// wrapWidth splits s into display rows of at most width cells (soft wrap at a
// cell boundary; wide runes never straddle a row). A blank line yields one
// empty row.
func wrapWidth(s string, width int) []string {
	if width <= 0 {
		return []string{""}
	}
	if s == "" {
		return []string{""}
	}
	out := make([]string, 0, textWidth(s)/width+1)
	var cur []rune
	w := 0
	for _, r := range s {
		rw := runeWidth(r)
		if rw == 0 {
			cur = append(cur, r)
			continue
		}
		if w+rw > width && len(cur) > 0 {
			out = append(out, string(cur))
			cur = cur[:0]
			w = 0
		}
		cur = append(cur, r)
		w += rw
	}
	if len(cur) > 0 || len(out) == 0 {
		out = append(out, string(cur))
	}
	return out
}

// wrapRowCount returns how many display rows s occupies at the given width.
func wrapRowCount(s string, width int) int {
	if width <= 0 || s == "" {
		return 1
	}
	w := 0
	rows := 1
	for _, r := range s {
		rw := runeWidth(r)
		if rw == 0 {
			continue
		}
		if w+rw > width && w > 0 {
			rows++
			w = 0
		}
		w += rw
	}
	return rows
}
