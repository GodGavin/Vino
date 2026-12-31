// Package etcdlock is the compile-time API of the platform module myos/siloplat/etcdlock.
package etcdlock

import (
	"errors"
	"os"
)

var ErrLocked = errors.New("fileutil: file already locked")

func TryLockFile(path string, flag int, perm os.FileMode) (*os.File, error) { return nil, nil }

func LockFile(path string, flag int, perm os.FileMode) (*os.File, error) { return nil, nil }