package dep1

import "fmt"

var calls int

// Answer is an exported package variable (cross-module data import).
var Answer = 42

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

// Counter is an exported type used across the module boundary.
type Counter struct {
	N int
}

// NewCounter allocates a Counter in the dependency module.
func NewCounter(n int) *Counter { return &Counter{N: n} }

// Inc advances the counter.
func (c *Counter) Inc() int {
	c.N++
	return c.N
}

// String implements fmt.Stringer (used for cross-module interface/type identity).
func (c *Counter) String() string {
	return fmt.Sprintf("Counter(%d)", c.N)
}

// Run is the module entry; it roots the exported API in the metadata link.
func Run() int {
	c := NewCounter(1)
	fmt.Println("dep1:", Version(), Add(1, 2), "calls", Calls(), Answer, c.Inc(), c)
	return 0
}
