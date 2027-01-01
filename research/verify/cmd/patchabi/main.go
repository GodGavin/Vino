package main

import (
	"encoding/binary"
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: patchabi <in.myx> <out.myx>")
		os.Exit(2)
	}
	b, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	if len(b) < 28 || string(b[:4]) != "MYXP" {
		panic("bad image")
	}
	off := 28
	for off+8 <= len(b) {
		tag := binary.LittleEndian.Uint32(b[off:])
		n := int(binary.LittleEndian.Uint32(b[off+4:]))
		p := off + 8
		if tag == 3 {
			nameLen := int(binary.LittleEndian.Uint32(b[p:]))
			abiOff := p + 4 + nameLen
			if abiOff+4 > p+n {
				panic("bad import record")
			}
			binary.LittleEndian.PutUint32(b[abiOff:], 1)
			fmt.Printf("patched import abi at %d\n", abiOff)
		}
		off = p + n
	}
	if err := os.WriteFile(os.Args[2], b, 0644); err != nil {
		panic(err)
	}
}
