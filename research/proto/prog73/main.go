// myos/mod73 is a normal Go program: the module image entry is main.main.
// Building it with GOOS=myos produces mod73-meta.myx.
package main

import "fmt"

func main() {
	Save()
	fmt.Println(Run())
}
