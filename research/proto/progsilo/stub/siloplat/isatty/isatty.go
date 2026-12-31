// Package isatty is the compile-time API of the platform module myos/siloplat/isatty.
package isatty

func IsTerminal(fd uintptr) bool { return false }

func IsCygwinTerminal(fd uintptr) bool { return false }
