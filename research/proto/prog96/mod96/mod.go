package mod96

import (
	"fmt"
	"os"
)

// Run calls os.Exit from module code. A MyOS host intercepts that (os.MyOSExitHook)
// so a module can never terminate the host process; the host reports the
// request and keeps running. The line after os.Exit must not run.
func Run() int {
	fmt.Println("before-exit-line")
	os.Exit(7)
	fmt.Println("after-exit-line")
	return 42
}
