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
