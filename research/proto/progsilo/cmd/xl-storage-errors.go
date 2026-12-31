// Copyright (c) 2015-2021 MinIO, Inc.
//
// This file is part of MinIO Object Storage stack
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <http://www.gnu.org/licenses/>.

package cmd

import (
	hostos "myos/siloplat/hostos"
	eerr "myos/siloplat/errno"
	"errors"
	"os"
	"syscall"
)

// Use a distinct error per failure, as with os.PathError. Unrelated storage
// paths must not gain a common vote or be decoded as an invalid key.
const storagePathTooLong = "storage path too long"

// On Linux the raw errno has the same text as errFileNameTooLong. Only
// the storage layer can identify an object name error. Do not give a raw
// path failure that meaning when converting to an object or peer error.
func unwrapStorageError(err error) error {
	err = unwrapAll(err)
	if hostos.GOOS == "linux" && eerr.Eq(err, eerr.ENAMETOOLONG) {
		return errors.New(storagePathTooLong)
	}
	return err
}

// No space left on device error
func isSysErrNoSpace(err error) bool {
	return eerr.Is(err, eerr.ENOSPC)
}

// Invalid argument, unsupported flags such as O_DIRECT
func isSysErrInvalidArg(err error) bool {
	return eerr.Is(err, eerr.EINVAL)
}

// Input/output error
func isSysErrIO(err error) bool {
	return eerr.Is(err, eerr.EIO)
}

// Check if the given error corresponds to EISDIR (is a directory).
func isSysErrIsDir(err error) bool {
	return eerr.Is(err, eerr.EISDIR)
}

// Check if the given error corresponds to ENOTDIR (is not a directory).
func isSysErrNotDir(err error) bool {
	return eerr.Is(err, eerr.ENOTDIR)
}

// Check if the given error corresponds to the ENAMETOOLONG (name too long).
func isSysErrTooLong(err error) bool {
	return eerr.Is(err, eerr.ENAMETOOLONG)
}

// Check if the given error corresponds to the ELOOP (too many symlinks).
func isSysErrTooManySymlinks(err error) bool {
	return eerr.Is(err, eerr.ELOOP)
}

// Check if the given error corresponds to ENOTEMPTY for unix,
// EEXIST for solaris variants,
// and ERROR_DIR_NOT_EMPTY for windows (directory not empty).
func isSysErrNotEmpty(err error) bool {
	if eerr.Is(err, eerr.ENOTEMPTY) {
		return true
	}
	if eerr.Is(err, eerr.EEXIST) && hostos.GOOS == "solaris" {
		return true
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		if hostos.GOOS == globalWindowsOSName {
			var errno syscall.Errno
			if errors.As(pathErr.Err, &errno) {
				// ERROR_DIR_NOT_EMPTY
				return errno == 0x91
			}
		}
	}
	return false
}

// Check if the given error corresponds to the specific ERROR_PATH_NOT_FOUND for windows
func isSysErrPathNotFound(err error) bool {
	if hostos.GOOS != globalWindowsOSName {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return eerr.Eq(pathErr.Err, eerr.ENOENT)
		}
		return false
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		var errno syscall.Errno
		if errors.As(pathErr.Err, &errno) {
			// ERROR_PATH_NOT_FOUND
			return errno == 0x03
		}
	}
	return false
}

// Check if the given error corresponds to the specific ERROR_INVALID_HANDLE for windows
func isSysErrHandleInvalid(err error) bool {
	if hostos.GOOS != globalWindowsOSName {
		return false
	}
	// Check if err contains ERROR_INVALID_HANDLE errno
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		var errno syscall.Errno
		if errors.As(pathErr.Err, &errno) {
			// ERROR_PATH_NOT_FOUND
			return errno == 0x6
		}
	}
	return false
}

func isSysErrCrossDevice(err error) bool {
	return eerr.Is(err, eerr.EXDEV)
}

// Check if given error corresponds to too many open files
func isSysErrTooManyFiles(err error) bool {
	return eerr.Is(err, eerr.ENFILE) || eerr.Is(err, eerr.EMFILE)
}

func osIsNotExist(err error) bool {
	return errors.Is(err, os.ErrNotExist)
}

func osIsPermission(err error) bool {
	return errors.Is(err, os.ErrPermission) || eerr.Is(err, eerr.EROFS)
}

func osIsExist(err error) bool {
	return errors.Is(err, os.ErrExist)
}
