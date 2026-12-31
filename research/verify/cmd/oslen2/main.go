package main

import "runtime"

var a [len(runtime.GOOS)]byte

func main() { println(len(a)) }
