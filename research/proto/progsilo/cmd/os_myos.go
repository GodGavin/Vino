// MyOS crossos adapter: the Windows cmd OS helpers (cmd/os_windows.go). The
// Win32 directory enumeration (FindFirstFile/FindNextFile) and the errno
// classification live in the platform module myos/siloplat/silooswin; the
// filtering logic below is the upstream Windows implementation.

//go:build myos

package cmd

import (
	"os"

	plat "myos/siloplat/silooswin"
)

func access(name string) error {
	_, err := os.Lstat(name)
	return err
}

func osMkdirAll(dirPath string, perm os.FileMode, _ string) error {
	// baseDir is not honored in windows platform
	return os.MkdirAll(dirPath, perm)
}

func syscallErrToFileErr(dirPath string, err error) error {
	switch {
	case err == nil:
		return nil
	case plat.IsFileNotFound(err):
		return errFileNotFound
	case plat.IsAccessDenied(err):
		return errFileAccessDenied
	default:
		// Fails on file not found and when not a directory.
		return osErrToFileErr(&os.PathError{
			Op:   "FindNextFile",
			Path: dirPath,
			Err:  err,
		})
	}
}

func readDirEntries(dirPath string, _ bool, filter func(name string, typ os.FileMode) error) error {
	entries, err := plat.ReadDir(dirPath)
	if err != nil {
		if err = syscallErrToFileErr(dirPath, err); err == errFileNotFound {
			return nil
		}
		return err
	}
	for _, e := range entries {
		name := e.Name
		if name == "" || name == "." || name == ".." { // Useless names
			continue
		}
		var typ os.FileMode // regular file
		switch {
		case e.IsReparse:
			// Reparse point is a symlink
			fi, err := os.Stat(pathJoin(dirPath, name))
			if err != nil {
				// It got deleted in the meantime, not found
				// or returns too many symlinks ignore this
				// file/directory.
				if osIsNotExist(err) || isSysErrPathNotFound(err) ||
					isSysErrTooManySymlinks(err) {
					continue
				}
				return err
			}
			if fi.IsDir() {
				// Ignore symlinked directories.
				continue
			}
			typ = fi.Mode()
		case e.IsDir:
			typ = os.ModeDir
		}
		if err = filter(name, typ); err == errDoneForNow {
			// filtering requested to return by caller.
			return nil
		}
	}
	return nil
}

func readDirWithOpts(dirPath string, opts readDirOpts) (entries []string, err error) {
	dirEntries, err := plat.ReadDir(dirPath)
	if err != nil {
		if plat.IsFileNotFound(err) {
			return nil, nil
		}
		return nil, syscallErrToFileErr(dirPath, err)
	}
	count := opts.count
	for _, e := range dirEntries {
		if count == 0 {
			break
		}
		name := e.Name
		if name == "" || name == "." || name == ".." { // Useless names
			continue
		}
		switch {
		case e.IsReparse:
			// Reparse point is a symlink
			fi, err := os.Stat(pathJoin(dirPath, name))
			if err != nil {
				if osIsNotExist(err) || isSysErrPathNotFound(err) ||
					isSysErrTooManySymlinks(err) {
					continue
				}
				return nil, err
			}
			if !opts.followDirSymlink && fi.IsDir() {
				// directory symlinks are ignored.
				continue
			}
		case e.IsDir:
			name += SlashSeparator
		}
		count--
		entries = append(entries, name)
	}
	return entries, nil
}

func globalSync() {
	// no-op on windows
}
