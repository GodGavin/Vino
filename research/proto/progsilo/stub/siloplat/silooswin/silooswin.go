// Package silooswin is the compile-time API of the platform module myos/siloplat/silooswin.
package silooswin

type DirEntry struct {
	Name      string
	IsDir     bool
	IsReparse bool
}

func ReadDir(dirPath string) ([]DirEntry, error) { return nil, nil }

func IsFileNotFound(err error) bool { return false }

func IsAccessDenied(err error) bool { return false }

func Exec(argv0 string, argv, envv []string) error { return nil }
