package main

import (
	"debug/elf"
	"fmt"
	"os"
	"strings"
)

func main() {
	f, err := elf.Open(os.Args[1])
	if err != nil {
		panic(err)
	}
	defer f.Close()
	syms, err := f.Symbols()
	if err != nil {
		panic(err)
	}
	for _, s := range syms {
		if strings.Contains(s.Name, os.Args[2]) {
			fmt.Printf("%s size=%d value=%x\n", s.Name, s.Size, s.Value)
		}
	}
}
