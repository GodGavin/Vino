// myos/mod61 is a normal Go program: the module image entry is main.main.
// Building it with GOOS=myos produces mod61-meta.myx.
package main

import "fmt"

func main() {
	fmt.Println(Run())
}
