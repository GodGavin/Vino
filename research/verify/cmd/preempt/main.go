package main

import (
	"fmt"
	"os"
	"runtime"
	"time"
)

var sink uint64

func main() {
	runtime.GOMAXPROCS(1)
	started := make(chan struct{})
	go func() {
		close(started)
		for {
			sink++
		}
	}()
	<-started
	done := make(chan struct{})
	go func() {
		time.Sleep(50 * time.Millisecond)
		close(done)
	}()
	select {
	case <-done:
		fmt.Println("preempt-ok")
	case <-time.After(2 * time.Second):
		fmt.Println("preempt-timeout")
		os.Exit(1)
	}
}
