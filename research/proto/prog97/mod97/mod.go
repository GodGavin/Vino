package mod97

import "fmt"

// Run panics from module code. A MyOS host contains the panic (module call
// wrapper) so a faulty module cannot take the host down; the host keeps
// running and can load or run other modules.
func Run() int {
	fmt.Println("before-panic-line")
	panic("mod97 boom")
}
