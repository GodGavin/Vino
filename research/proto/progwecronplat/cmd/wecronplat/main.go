// myos/wecronplat is the WeCronGo Windows platform module: the only part of
// WeCronGo that is OS-specific. The root package wecronplat links the pure-Go
// SQLite driver (modernc.org/sqlite and its Windows libc/syscall layer) and
// registers the "sqlite" database/sql driver in the host process when the
// module's init runs; cmd/wecronplat is the program entry main.main.
//
//	go build -myoshost=windows -o modwecronplat-win-meta.myx ./cmd/wecronplat
package main

import "myos/wecronplat"

func main() { _ = wecronplat.Driver }
