package main

import (
	"fmt"
	"runtime"
)

var a [len(runtime.GOOS)]byte

func main() { fmt.Println(runtime.GOOS, len(a)) }
