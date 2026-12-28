// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package myoscore

import "sync"

// clipboardRead and clipboardWrite access the system clipboard behind the
// full-screen console. They are variables so unit tests can substitute an
// in-memory clipboard.
var (
	clipboardRead  = platformClipboardRead
	clipboardWrite = platformClipboardWrite
)

// fallbackClip is an in-console clipboard used when the system clipboard is
// unavailable (for example a locked workstation or a headless/CI session where
// OpenClipboard is denied). Copy and paste still work inside the console.
var (
	fallbackMu   sync.Mutex
	fallbackClip string
)

// copyToClipboard writes text to the system clipboard and remembers it in the
// in-console fallback clipboard. It reports whether the system clipboard was
// updated (false means the fallback clipboard holds the text).
func copyToClipboard(text string) bool {
	fallbackMu.Lock()
	fallbackClip = text
	fallbackMu.Unlock()
	return clipboardWrite(text)
}

// pasteFromClipboardText returns the system clipboard's text, or the in-console
// fallback clipboard when the system clipboard is empty or unreadable. The
// second result reports whether the text came from the system clipboard.
func pasteFromClipboardText() (string, bool) {
	if s := clipboardRead(); s != "" {
		return s, true
	}
	fallbackMu.Lock()
	s := fallbackClip
	fallbackMu.Unlock()
	return s, false
}
