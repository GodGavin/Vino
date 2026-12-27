// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package os

// MyOSDirInfo aliases the unexported directory-info type so the MyOS host
// loader can obtain the canonical host type descriptor for modules whose
// inlined os package code references *os.dirInfo.
type MyOSDirInfo = dirInfo

// MyOSExitHook, when non-nil, is called at the start of os.Exit before the
// process exits. A MyOS host loader sets it while module code runs so that a
// module calling os.Exit (directly or through log.Fatal) cannot terminate the
// host process: the hook panics with a sentinel value that the loader's
// module-call wrapper recovers and reports. The host clears the hook (or sets
// it to nil) when it wants to exit itself.
var MyOSExitHook func(code int)

// MyOSStdioHook, when non-nil, intercepts reads and writes on os.Stdin,
// os.Stdout and os.Stderr (see file_posix.go's read/write). which is 0 for
// stdin, 1 for stdout, 2 for stderr. The buffer is passed as a uintptr-encoded
// address so that escape analysis keeps it non-escaping (see the comment in
// file_posix.go); the hook must consume the bytes synchronously before
// returning handled=true. The MyOS/Vino host loader installs a hook that routes
// a module goroutine's terminal I/O to that module's own virtual terminal
// (and, in the full-screen console, routes host writes to the management
// console pane). The hook returns handled=false to fall through to the real
// file operation.
var MyOSStdioHook func(which int, buf uintptr, size int, write bool) (n int, err error, handled bool)
