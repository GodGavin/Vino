// Package wecronx is the crossos entry module for the real WeCronGo service.
//
// WeCronGo's third-party dependencies (modernc SQLite's libc, go-isatty,
// x/sys) and its signal handling are OS-specific, so the application image is
// a host=windows native module (module name myos/wecron, built by
// research/verify/build-wecron-module.sh). This crossos module is compiled
// with GOOS=myos against the crossos stdlib contract and a compile-time stub
// of myos/wecron; it declares the dependency myos/wecron host=windows and,
// at runtime, its import of myos/wecron.Run binds to the loaded platform
// module's exported symbol.
package wecronx

import (
	"fmt"
	"os"

	"myos/wecron"
)

// Run is the crossos entry. It prints the crossos->platform hand-off banner
// and then starts the real WeCronGo service from the host=windows platform
// module.
func Run() int {
	fmt.Fprintln(os.Stdout, "wecronx: crossos entry -> platform module myos/wecron (host=windows)")
	return wecron.Run()
}
