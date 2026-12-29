// myos/wecron is the WeCronGo platform module (module myos/wecron): the root
// package wecron is the application library (exports Run); cmd/wecron is the
// program (entry main.main). It is an OS-specific module built with
//
//	GOOS=myos go build -myoshost=windows -o modwecron-win-meta.myx ./cmd/wecron
//
// (Windows standard library / build tags / syscalls; host=windows, abi=native).
package main

import (
	"os"

	"myos/wecron"
)

func main() {
	if code := wecron.Run(); code != 0 {
		os.Exit(code)
	}
}
