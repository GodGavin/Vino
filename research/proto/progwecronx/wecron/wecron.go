// Package wecron is the compile-time contract stub of the host=windows
// platform module myos/wecron — the real WeCronGo application image built
// natively for Windows (modernc SQLite's libc, go-isatty, x/sys and syscall
// signal handling live there). The crossos launcher is compiled GOOS=myos
// against this stub; at runtime its import binds to the loaded platform
// module's exported symbol myos/wecron.Run.
package wecron

// Run starts the WeCronGo service (provided by the host=windows platform
// module myos/wecron).
func Run() int { return 0 }
