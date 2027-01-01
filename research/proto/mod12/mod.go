package main

import _ "unsafe"

//go:linkname hostDone myos/host.Done
func hostDone()

func main() { hostDone() }
