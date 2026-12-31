// Package osflags is the compile-time API of the platform module
// myos/siloplat/osflags. Values are the Windows ones (the platform module this
// application depends on is the Windows module); calls bind to the loaded
// platform module at load time.
package osflags

const (
	O_APPEND = 1024
	O_CREATE = 64
	O_EXCL   = 128
	O_SYNC   = 4096
	O_TRUNC  = 512

	DevNull           = "NUL"
	PathSeparator     = '\\'
	PathListSeparator = ';'
	Separator         = '\\'
	ListSeparator     = ';'
)
