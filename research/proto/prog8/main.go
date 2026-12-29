// myos/mod8 is a normal Go program: the module image entry is main.main.
// Building it with GOOS=myos produces mod8-meta.myx.
package main

import "fmt"

func main() {
	fmt.Println(SumSlice(10))
}
