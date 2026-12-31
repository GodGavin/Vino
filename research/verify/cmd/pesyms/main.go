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
	for _, s := range f.Symbols {
		switch s.Name {
		case "runtime.writeBarrier", "runtime.gcWriteBarrier1", "runtime.gcWriteBarrier2", "runtime.morestack_noctxt", "runtime.morestack", "runtime.newobject", "runtime.newproc", "main.hostAnchor":
			fmt.Printf("%s sec=%d val=%x\n", s.Name, s.SectionNumber, s.Value)
		}
	}
}
