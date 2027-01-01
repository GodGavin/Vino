package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync"
	"syscall"
	"time"
)

func main() {
	mode := "sync"
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}
	runtime.GOMAXPROCS(1)
	prev := debug.SetMaxThreads(32)
	defer debug.SetMaxThreads(prev)
	dir := filepath.Join("research", "verify", "tmp")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		panic(err)
	}
	path := filepath.Join(dir, "asyncfile.bin")
	w, err := os.Create(path)
	if err != nil {
		panic(err)
	}
	data := make([]byte, 1<<20)
	for i := range data {
		data[i] = byte(i)
	}
	if _, err := w.WriteAt(data, 0); err != nil {
		panic(err)
	}
	if err := w.Sync(); err != nil {
		panic(err)
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	defer os.Remove(path)

	flags := os.O_RDONLY
	if mode == "overlapped" {
		flags |= int(syscall.FILE_FLAG_OVERLAPPED)
	}
	const n = 128
	files := make([]*os.File, n)
	for i := range files {
		f, err := os.OpenFile(path, flags, 0)
		if err != nil {
			panic(err)
		}
		files[i] = f
	}
	defer func() {
		for _, f := range files {
			f.Close()
		}
	}()
	var wg sync.WaitGroup
	start := time.Now()
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			buf := make([]byte, 64<<10)
			for j := 0; j < 16; j++ {
				if _, err := files[i].ReadAt(buf, int64((i*4096+j*4096)%len(data))); err != nil {
					panic(err)
				}
			}
		}(i)
	}
	wg.Wait()
	fmt.Printf("asyncfile-ok mode=%s goroutines=%d maxThreads=32 reads=%d elapsed=%s\n", mode, runtime.NumGoroutine(), n*16, time.Since(start))
}
