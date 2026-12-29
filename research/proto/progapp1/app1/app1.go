package app1

import (
	"fmt"

	"myos/dep1"
)

// Run is the crossos app entry. It calls into the loaded dep1 module
// (crossos -> crossos): the dep1 package source in this prog dir only
// supplies compile-time signatures; at runtime the imports bind to the
// loaded dep1 image's exported symbols.
//
// Exercises cross-module function calls, a data import (dep1.Answer), a
// cross-module type allocated by the dependency (dep1.Counter), a direct
// method call, boxing the dependency type into an interface (type descriptor
// identity) and a type assertion against the dependency type.
func Run() int {
	fmt.Println("app1:", dep1.Version(), "add=", dep1.Add(20, 22))
	fmt.Println("app1: data", dep1.Answer)
	c := dep1.NewCounter(5)
	c.Inc()
	fmt.Println("app1: counter", c.N, c.String())
	fmt.Println("app1: boxed", fmt.Sprint(c))
	if c2, ok := any(c).(*dep1.Counter); ok {
		fmt.Println("app1: assert", c2.N)
	} else {
		fmt.Println("app1: assert FAILED")
	}
	return 0
}
