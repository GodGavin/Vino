package main

import "strings"

func Run() int {
	var b strings.Builder
	b.WriteString("ab")
	b.WriteByte('c')
	return b.Len()
}
