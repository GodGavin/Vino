package mod95

import (
	"fmt"
	"log"
	"os"
)

// Run exercises module-side output: the host captures the module's own
// stdout, stderr and log output while the module runs and shows it attributed
// to the module generation (interactive console and HTTP /api/run).
func Run() int {
	fmt.Println("module-output-line stdout")
	fmt.Fprintln(os.Stderr, "module-output-line stderr")
	log.Println("module-output-line log")
	return 42
}
