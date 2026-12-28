package dep1

import "fmt"

var calls int

// Version is exported for dependent modules (crossos -> crossos dependency).
func Version() string {
	calls++
	return "dep1-v1"
}

// Add is exported for dependent modules.
func Add(a, b int) int {
	calls++
	return a + b
}

func Calls() int { return calls }

// Run is the module entry; it roots Version/Add in the metadata link.
func Run() int {
	fmt.Println("dep1:", Version(), Add(1, 2), "calls", Calls())
	return 0
}
