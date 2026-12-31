package main

import (
	"debug/elf"
	"fmt"
	"os"
)

func main() {
	f, err := elf.Open(os.Args[1])
	if err != nil {
		panic(err)
	}
	defer f.Close()
	syms, err := f.Symbols()
	fmt.Printf("symbols=%d err=%v\n", len(syms), err)
	for _, s := range syms {
		switch s.Name {
		case "main.main", "runtime.makeslice", "runtime.morestack_noctxt.abi0", "runtime.pclntab", "go:func.*", "runtime.types", "runtime.etypes", "main.hostAnchor":
			fmt.Printf("sym %q value=%x size=%x\n", s.Name, s.Value, s.Size)
		}
	}
}
