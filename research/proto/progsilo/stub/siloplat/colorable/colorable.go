// Package colorable is the compile-time API of the platform module myos/siloplat/colorable.
package colorable

import (
	"io"
	"os"
)

func NewColorable(file *os.File) io.Writer { return nil }

func NewColorableStdout() io.Writer { return nil }

func NewColorableStderr() io.Writer { return nil }

func EnableColorsStdout(enabled *bool) func() { return nil }