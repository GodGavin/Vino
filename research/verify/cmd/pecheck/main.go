package main

import (
	"debug/pe"
	"fmt"
	"os"
)

func main() {
	f, err := pe.Open(os.Args[1])
	if err != nil {
		panic(err)
	}
	defer f.Close()
	for _, s := range f.Sections {
		fmt.Printf("%-12s va=%x vsize=%x size=%d\n", s.Name, s.VirtualAddress, s.VirtualSize, s.Size)
	}
}
