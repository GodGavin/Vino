// myos/mod85 is a normal Go program: the module image entry is main.main.
// Building it with GOOS=myos produces myos-mod85-meta.myx.
package main

import (
	"fmt"

	"myos/mod85/mod85"
)

func Run() int { return mod85.Run() }

// Type and Itab expose the module type and itab pointers for the host-side
// cross-generation identity test (same module type across hot-update
// generations must resolve to the same canonical type/itab).
func Type() int { return mod85.Type() }

func Itab() int { return mod85.Itab() }

func main() { fmt.Println(Run()) }
