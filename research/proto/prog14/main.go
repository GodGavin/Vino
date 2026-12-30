// myos/mod14 is a normal Go program: the module image entry is main.main.
// Building it with GOOS=myos produces mod14-meta.myx.
package main

import "fmt"

func main() {
	fmt.Println(MaxInt(3, 7), MaxInt(9, 2))
}
