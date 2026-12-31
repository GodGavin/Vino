// Package osflags exposes the host OS's os/filepath flag and path constants
// through the platform module. The crossos stdlib contract only carries the
// portable subset (O_RDONLY/O_WRONLY/O_RDWR/SEEK_*): O_CREATE/O_APPEND/... and
// the path separators are OS-specific values, so the crossos application /
// vendor code obtains them from the OS-specific platform module (the Windows
// module returns the Windows values a native Windows build would use).
package osflags

import (
	"os"
	"path/filepath"
)

const (
	O_APPEND = os.O_APPEND
	O_CREATE = os.O_CREATE
	O_EXCL   = os.O_EXCL
	O_SYNC   = os.O_SYNC
	O_TRUNC  = os.O_TRUNC

	DevNull           = os.DevNull
	PathSeparator     = os.PathSeparator
	PathListSeparator = os.PathListSeparator
	Separator         = filepath.Separator
	ListSeparator     = filepath.ListSeparator
)
