package main

import (
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"strings"
)

type entry struct {
	name     string
	mode     uint32
	uid      uint32
	gid      uint32
	nlink    uint32
	mtime    uint32
	data     []byte
	devmajor uint32
	devminor uint32
	rdevmaj  uint32
	rdevmin  uint32
}

func writeEntry(w io.Writer, e entry) error {
	name := append([]byte(e.name), 0)
	hdr := fmt.Sprintf("070701%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x",
		0, e.mode, e.uid, e.gid, e.nlink, e.mtime, len(e.data), e.devmajor, e.devminor, e.rdevmaj, e.rdevmin, len(name), 0)
	if _, err := io.WriteString(w, hdr); err != nil {
		return err
	}
	if _, err := w.Write(name); err != nil {
		return err
	}
	for i := 110 + len(name); i%4 != 0; i++ {
		if _, err := w.Write([]byte{0}); err != nil {
			return err
		}
	}
	if _, err := w.Write(e.data); err != nil {
		return err
	}
	for i := len(e.data); i%4 != 0; i++ {
		if _, err := w.Write([]byte{0}); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: mkinitramfs <out.cpio.gz> <init-binary> [name=path ...]")
		os.Exit(2)
	}
	outPath := os.Args[1]
	initData, err := os.ReadFile(os.Args[2])
	if err != nil {
		panic(err)
	}
	entries := []entry{
		{name: "init", mode: 0100755, nlink: 1, data: initData},
	}
	for _, arg := range os.Args[3:] {
		eq := strings.IndexByte(arg, '=')
		if eq <= 0 {
			panic("bad file spec (want name=path): " + arg)
		}
		name := arg[:eq]
		data, err := os.ReadFile(arg[eq+1:])
		if err != nil {
			panic(err)
		}
		entries = append(entries, entry{name: name, mode: 0100644, nlink: 1, data: data})
	}
	entries = append(entries,
		entry{name: "dev", mode: 0040755, nlink: 2},
		entry{name: "dev/console", mode: 0020600, nlink: 1, rdevmaj: 5, rdevmin: 1},
		entry{name: "dev/null", mode: 0020666, nlink: 1, rdevmaj: 1, rdevmin: 3},
	)
	f, err := os.Create(outPath)
	if err != nil {
		panic(err)
	}
	gz := gzip.NewWriter(f)
	for _, e := range entries {
		if err := writeEntry(gz, e); err != nil {
			panic(err)
		}
	}
	if err := writeEntry(gz, entry{name: "TRAILER!!!", nlink: 1}); err != nil {
		panic(err)
	}
	if err := gz.Close(); err != nil {
		panic(err)
	}
	if err := f.Close(); err != nil {
		panic(err)
	}
	fmt.Printf("wrote %s (%d bytes init, %d extra files)\n", outPath, len(initData), len(os.Args)-3)
}
