package app1

import (
	"fmt"

	"myos/dep1"
)

// Run is the crossos app entry. It calls into the loaded dep1 module
// (crossos -> crossos): the dep1 package source in this prog dir only
// supplies compile-time signatures; at runtime the imports bind to the
// loaded dep1 image's exported symbols.
func Run() int {
	fmt.Println("app1:", dep1.Version(), "add=", dep1.Add(20, 22))
	return 0
}
