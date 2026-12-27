package mod98

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

// Run is an interactive module: it reads lines from its own stdin (os.Stdin)
// and echoes each one to its own stdout until stdin is closed (EOF).
//
// The host routes this module's os.Stdin/os.Stdout/os.Stderr to the module's
// own virtual terminal, so its keyboard input and its output never mix with
// the management console or with other modules: input typed in its console
// pane (or sent with the `input` command) reaches only this module's stdin,
// and every line it prints appears only in its pane / under its `[gen N]`
// prefix.
func Run() int {
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		fmt.Println("echo:" + strings.TrimSpace(sc.Text()))
	}
	return 42
}
