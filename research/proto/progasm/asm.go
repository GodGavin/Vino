package main

// Add is implemented in add_amd64.s (ABI0 assembly).
func Add(a, b int) int

// AddBias is implemented in add_amd64.s and reads the package variable bias.
func AddBias(a int) int

var bias = 7

// helper is a Go function called from assembly.
func helper(x int) int { return x*3 + 1 }

// CallGo is implemented in add_amd64.s and calls helper (ABI0 -> ABIInternal).
func CallGo(x int) int

// Run is the module entry: Go -> asm, asm -> Go, and asm reading module data.
func Run() int {
	return Add(20, 22)*1000 + AddBias(1)*10 + CallGo(5)
}
