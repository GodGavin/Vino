// MyOS crossos adapter: the crossos build runs the Windows behaviour of this
// package. The OS-specific implementation lives in the platform module
// myos/siloplat (built with `GOOS=myos go build -myoshost=windows`); this file
// only forwards to it. Upstream Windows/unix files are unchanged.

//go:build myos

package lock

import (
	"errors"
	"os"

	plat "myos/siloplat/lock"
)

func Open(path string, flag int, perm os.FileMode) (*os.File, error) {
	return plat.Open(path, flag, perm)
}

func TryLockedOpenFile(path string, flag int, perm os.FileMode) (*LockedFile, error) {
	lk, err := plat.TryLockedOpenFile(path, flag, perm)
	return wrapLockedFile(lk, err)
}

func LockedOpenFile(path string, flag int, perm os.FileMode) (*LockedFile, error) {
	lk, err := plat.LockedOpenFile(path, flag, perm)
	return wrapLockedFile(lk, err)
}

func wrapLockedFile(lk *plat.LockedFile, err error) (*LockedFile, error) {
	if err != nil {
		if errors.Is(err, plat.ErrAlreadyLocked) {
			return nil, ErrAlreadyLocked
		}
		return nil, err
	}
	if lk == nil {
		return nil, nil
	}
	return &LockedFile{File: lk.File}, nil
}
