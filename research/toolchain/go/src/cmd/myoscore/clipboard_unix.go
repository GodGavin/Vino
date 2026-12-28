// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build linux || darwin

package myoscore

import (
	"encoding/base64"
	"os"
)

// platformClipboardWrite copies text to the user's clipboard through the
// terminal using OSC 52. Most modern terminal emulators (including SSH
// sessions) support it; terminals that do not simply ignore the sequence.
func platformClipboardWrite(text string) bool {
	if text == "" {
		return false
	}
	enc := base64.StdEncoding.EncodeToString([]byte(text))
	seq := "\x1b]52;c;" + enc + "\x07"
	_, err := os.Stdout.Write([]byte(seq))
	return err == nil
}

// platformClipboardRead: on unix terminals pasting is delivered by the
// terminal itself as a bracketed-paste event (see term_unix.go), so there is
// no separate clipboard read.
func platformClipboardRead() string { return "" }
