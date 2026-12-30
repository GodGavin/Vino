// myos/asm is a normal Go program whose Add/AddBias/CallGo are implemented in
// add_amd64.s (ABI0 assembly): Go -> asm, asm -> Go, and asm reading module
// data. The image is built with `GOOS=myos go build -o asm-meta.myx .`.
package main

import "fmt"

func main() { fmt.Println(Run()) }
