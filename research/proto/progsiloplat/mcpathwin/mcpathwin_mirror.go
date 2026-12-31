// MyOS: Windows mirror helpers used by mc's local mirror (file IDs, lock /
// delete-on-close spills, process liveness, unsupported-operation predicates).
package mcpathwin

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// MirrorFileIDFromFd returns the volume / file ID and creation time of the
// file handle (GetFileInformationByHandle + FileIdInfo).
func MirrorFileIDFromFd(fd uintptr) (device, inode, inodeHigh uint64, changeNS int64, err error) {
	h := windows.Handle(fd)
	var st windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &st); err != nil {
		return 0, 0, 0, 0, err
	}
	changeNS = st.CreationTime.Nanoseconds()
	var full struct {
		Volume uint64
		ID     [16]byte
	}
	err = windows.GetFileInformationByHandleEx(h, windows.FileIdInfo, (*byte)(unsafe.Pointer(&full)), uint32(unsafe.Sizeof(full)))
	switch err {
	case nil:
		device = full.Volume
		inode = binary.LittleEndian.Uint64(full.ID[:8])
		inodeHigh = binary.LittleEndian.Uint64(full.ID[8:])
	case windows.ERROR_NOT_SUPPORTED, windows.ERROR_INVALID_PARAMETER, windows.ERROR_INVALID_FUNCTION:
		device = uint64(st.VolumeSerialNumber)
		inode = uint64(st.FileIndexHigh)<<32 | uint64(st.FileIndexLow)
	default:
		return 0, 0, 0, 0, err
	}
	return device, inode, inodeHigh, changeNS, nil
}

func ErrNotSupported(err error) bool {
	return errors.Is(err, windows.ERROR_NOT_SUPPORTED) || errors.Is(err, windows.ERROR_INVALID_FUNCTION)
}

func ErrPublishExclusiveUnsupported(linkErr, renameErr error) bool {
	unsupported := func(err error) bool {
		return errors.Is(err, errors.ErrUnsupported) || ErrNotSupported(err) || errors.Is(err, windows.ERROR_INVALID_PARAMETER)
	}
	return unsupported(linkErr) && unsupported(renameErr)
}

func ProcessAlive(pid int) bool {
	const stillActive = 259
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return true
	}
	return code == stillActive
}

func NewMirrorSpill() (*os.File, error) {
	path := fmt.Sprintf("%s%cmcli-mirror-%d-%d", os.TempDir(), os.PathSeparator, os.Getpid(), time.Now().UnixNano())
	return os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR|windows.FILE_FLAG_DELETE_ON_CLOSE, 0o600)
}

func TryMirrorLock(fd uintptr, offset int64) (bool, error) {
	err := windows.LockFileEx(windows.Handle(fd), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{Offset: uint32(offset)})
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return false, nil
	}
	return err == nil, err
}

// RemoveMirrorDirectory removes a directory (or file) relative to a root.
func RemoveMirrorDirectory(parent *os.Root, name string) error {
	if err := parent.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
