// myos/mod94 is a normal Go program: the module image entry is main.main.
// Building it with GOOS=myos produces mod94-meta.myx.
package main

import "fmt"

func main() {
	fmt.Println(Run())
}
