// Package silooswin exposes the Win32 directory-enumeration calls used by
// silo's cmd OS helpers (the FindFirstFile/FindNextFile loop of
// cmd/os_windows.go).
package silooswin

import (
	"errors"
	"path/filepath"
	"syscall"
)

// DirEntry is one directory entry with the attributes the cmd helpers inspect.
type DirEntry struct {
	Name      string
	IsDir     bool
	IsReparse bool
}

func ReadDir(dirPath string) ([]DirEntry, error) {
	globAll := filepath.Clean(dirPath) + `\*`
	globAllP, err := syscall.UTF16PtrFromString(globAll)
	if err != nil {
		return nil, err
	}
	data := &syscall.Win32finddata{}
	handle, err := syscall.FindFirstFile(globAllP, data)
	if err != nil {
		return nil, err
	}
	defer syscall.FindClose(handle)
	var out []DirEntry
	for {
		name := syscall.UTF16ToString(data.FileName[:])
		if name != "" && name != "." && name != ".." {
			out = append(out, DirEntry{
				Name:      name,
				IsDir:     data.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY != 0,
				IsReparse: data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0,
			})
		}
		if err = syscall.FindNextFile(handle, data); err != nil {
			if errors.Is(err, syscall.ERROR_NO_MORE_FILES) {
				return out, nil
			}
			return out, err
		}
	}
}

func IsFileNotFound(err error) bool {
	return errors.Is(err, syscall.ERROR_FILE_NOT_FOUND)
}

func IsAccessDenied(err error) bool {
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED)
}

// Exec mirrors the Windows build's syscall.Exec call (cmd/service.go).
func Exec(argv0 string, argv, envv []string) error {
	return syscall.Exec(argv0, argv, envv)
}
