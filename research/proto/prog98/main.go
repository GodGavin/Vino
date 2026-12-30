// myos/mod98 is a normal Go program: the module image entry is main.main.
// Building it with GOOS=myos produces mod98-meta.myx.
package main

import "fmt"

func main() {
	fmt.Println(Run())
}
