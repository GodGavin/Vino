// Package wecron is the compile-time API of the platform module myos/wecron
// (the real WeCronGo application, built as an OS-specific module with
// `GOOS=myos go build -myoshost=windows`). The crossos launcher myos/wecronx is
// compiled against this OS-neutral stub; at load time its import binds to the
// loaded platform module's exported symbol myos/wecron.Run.
package wecron

// Run starts the WeCronGo service (provided by the platform module).
func Run() int { return 0 }
