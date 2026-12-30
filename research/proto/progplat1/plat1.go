package plat1

import (
	"fmt"
	"runtime"
)

// Who reports the platform identity; this module is a native host=windows
// module (GOOS=windows), so runtime.GOOS is legitimate here.
func Who() string {
	return "windows-platform(" + runtime.GOOS + ")"
}

func Run() int {
	fmt.Println("plat1:", Who())
	return 0
}
