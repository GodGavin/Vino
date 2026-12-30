// myos/mod47 is a normal Go program: the module image entry is main.main.
// Building it with GOOS=myos produces mod47-meta.myx.
package main

import "fmt"

func main() {
	fmt.Println(Run())
}
