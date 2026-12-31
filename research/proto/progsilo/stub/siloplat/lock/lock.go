// Package lock is the compile-time API of the platform module myos/siloplat/lock.
package lock

import (
	"errors"
	"os"
)

var ErrAlreadyLocked = errors.New("file already locked")

type LockedFile struct{ *os.File }

type RLockedFile struct {
	*LockedFile
}

func Open(path string, flag int, perm os.FileMode) (*os.File, error) { return nil, nil }
func TryLockedOpenFile(path string, flag int, perm os.FileMode) (*LockedFile, error) { return nil, nil }
func LockedOpenFile(path string, flag int, perm os.FileMode) (*LockedFile, error)    { return nil, nil }
