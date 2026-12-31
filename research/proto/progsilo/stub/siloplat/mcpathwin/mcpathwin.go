// Package mcpathwin is the compile-time API of the platform module myos/siloplat/mcpathwin.
package mcpathwin

import "os"

func NormalizePath(path string) string { return path }

func ExistingCopyDirName(path, name string) (string, error) { return name, nil }

func CopyLookupPath(path string) string { return path }

func MirrorFileIDFromFd(fd uintptr) (device, inode, inodeHigh uint64, changeNS int64, err error) {
	return 0, 0, 0, 0, nil
}

func ErrNotSupported(err error) bool { return false }

func ErrPublishExclusiveUnsupported(linkErr, renameErr error) bool { return false }

func ProcessAlive(pid int) bool { return false }

func NewMirrorSpill() (*os.File, error) { return nil, nil }

func TryMirrorLock(fd uintptr, offset int64) (bool, error) { return false, nil }

func RemoveMirrorDirectory(parent *os.Root, name string) error { return nil }
