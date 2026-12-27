// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package myoscore

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"os"
	"sync"
)

// ModuleExitPanic is the sentinel panic value raised by a MyOS host loader's
// os.MyOSExitHook when module code calls os.Exit (directly or through
// log.Fatal). The loader's module-call wrapper recovers it and reports the
// request instead of letting module code terminate the host process.
type ModuleExitPanic struct {
	Code int
}

// moduleCallMu serializes module invocations that capture module output,
// because capturing swaps the process-wide os.Stdout/os.Stderr and log output.
var moduleCallMu sync.Mutex

// InvokeModule calls a module function through the host's ABI wrapper and
// returns its result, the output the module wrote while running (fmt.Print*,
// os.Stdout, os.Stderr and the log package), and an error when the module
// panicked or requested process exit.
//
// A module can never terminate the host: os.Exit from module code (or from
// host library code it calls, such as log.Fatal) is turned into an error by
// the loader's os.MyOSExitHook, and any module panic is recovered here. The
// host decides when it exits.
func InvokeModule(host CtlHost, addr uintptr, a, b int) (result int, output string, err error) {
	moduleCallMu.Lock()
	defer moduleCallMu.Unlock()

	oldStdout, oldStderr := os.Stdout, os.Stderr
	pr, pw, pipeErr := os.Pipe()
	var buf bytes.Buffer
	done := make(chan struct{})
	if pipeErr == nil {
		os.Stdout, os.Stderr = pw, pw
		log.SetOutput(pw)
		go func() {
			_, _ = io.Copy(&buf, pr)
			close(done)
		}()
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				if me, ok := r.(ModuleExitPanic); ok {
					err = fmt.Errorf("module requested exit (code %d): ignored, host keeps running", me.Code)
					return
				}
				err = fmt.Errorf("module panic: %v", r)
			}
		}()
		result = host.Call(addr, a, b)
	}()
	if pipeErr == nil {
		os.Stdout, os.Stderr = oldStdout, oldStderr
		log.SetOutput(oldStderr)
		_ = pw.Close()
		<-done
		_ = pr.Close()
		output = buf.String()
	}
	return result, output, err
}
