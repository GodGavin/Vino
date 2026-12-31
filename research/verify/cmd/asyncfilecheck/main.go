package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func main() {
	dir := filepath.Join("research", "verify", "tmp")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		panic(err)
	}
	path := filepath.Join(dir, "asyncfilecheck.txt")
	w, err := os.Create(path)
	if err != nil {
		panic(err)
	}
	if _, err := w.WriteString("hello"); err != nil {
		panic(err)
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	defer os.Remove(path)

	f, err := os.Open(path)
	if err != nil {
		panic(err)
	}
	defaultDeadline := f.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 5)
	n, readErr := f.Read(buf)
	f.SetReadDeadline(time.Time{})
	f.Close()

	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		panic(err)
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		panic(err)
	}
	bf := os.NewFile(uintptr(h), path)
	blockingDeadline := bf.SetReadDeadline(time.Now().Add(time.Second))
	buf2 := make([]byte, 5)
	n2, readErr2 := bf.Read(buf2)
	bf.Close()

	fmt.Printf("default-deadline=%v read=%d data=%q err=%v\n", defaultDeadline, n, buf[:n], readErr)
	fmt.Printf("blocking-deadline=%v read=%d data=%q err=%v\n", blockingDeadline, n2, buf2[:n2], readErr2)
}
