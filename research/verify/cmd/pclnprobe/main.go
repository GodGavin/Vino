package main

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"fmt"
	"os"
	"strings"
)

func main() {
	f, err := pe.Open(os.Args[1])
	if err != nil {
		panic(err)
	}
	defer f.Close()
	magicBytes := []byte{0xf1, 0xff, 0xff, 0xff}
	var data []byte
	var baseName string
	var baseOff int
	for _, s := range f.Sections {
		d, err := s.Data()
		if err != nil {
			continue
		}
		for off := 0; off+72 <= len(d); {
			i := bytes.Index(d[off:], magicBytes)
			if i < 0 {
				break
			}
			off += i
			if off+72 <= len(d) && d[off+4] == 0 && d[off+5] == 0 && d[off+6] == 1 && d[off+7] == 8 {
				nfunc := binary.LittleEndian.Uint64(d[off+8:])
				nfiles := binary.LittleEndian.Uint64(d[off+16:])
				funcnameOff := binary.LittleEndian.Uint64(d[off+32:])
				pclnOff := binary.LittleEndian.Uint64(d[off+64:])
				if nfunc > 0 && nfunc < 1_000_000 && funcnameOff < uint64(len(d)-off) && pclnOff < uint64(len(d)-off) {
					data = d[off:]
					baseName = s.Name
					baseOff = off
					fmt.Printf("candidate section=%s off=%x nfunc=%d nfiles=%d funcnameOff=%x pclnOff=%x\n",
						baseName, baseOff, nfunc, nfiles, funcnameOff, pclnOff)
				}
			}
			off++
		}
	}
	if data == nil {
		panic("no pclntab header found")
	}
	fmt.Printf("PE symbols=%d\n", len(f.Symbols))
	for _, sym := range f.Symbols {
		if strings.Contains(sym.Name, "go:func") || strings.Contains(sym.Name, "findfunctab") ||
			strings.Contains(sym.Name, "pclntab") || strings.Contains(sym.Name, "CallHost") ||
			strings.Contains(sym.Name, "host.Add") || sym.Name == "runtime.types" || sym.Name == "runtime.etypes" ||
			strings.Contains(sym.Name, "type:myos/mod6.T") || sym.Name == "runtime.zerobase" ||
			strings.Contains(sym.Name, "memequal0") {
			fmt.Printf("sym %q sec=%d value=%x\n", sym.Name, sym.SectionNumber, sym.Value)
		}
	}
	u64 := func(off int) uint64 { return binary.LittleEndian.Uint64(data[off:]) }
	nfunc := int(u64(8))
	funcnameOff := int(u64(32))
	pclnOff := int(u64(64))
	pcln := data[pclnOff:]
	ftab := pcln
	for i := 0; i < nfunc; i++ {
		entryoff := binary.LittleEndian.Uint32(ftab[i*8:])
		funcoff := binary.LittleEndian.Uint32(ftab[i*8+4:])
		if int(funcoff)+8 > len(pcln) {
			continue
		}
		fn := pcln[int(funcoff):]
		nameOff := int32(binary.LittleEndian.Uint32(fn[4:]))
		nameStart := funcnameOff + int(nameOff)
		if nameStart < 0 || nameStart >= len(data) {
			continue
		}
		end := nameStart
		for end < len(data) && data[end] != 0 {
			end++
		}
		name := string(data[nameStart:end])
		if strings.Contains(name, "CallHost") || strings.Contains(name, "host.Add") || strings.Contains(name, "Spin") || strings.Contains(name, "UseInterface") || name == "main.main" {
			next := binary.LittleEndian.Uint32(ftab[(i+1)*8:])
			fmt.Printf("func %q i=%d entryoff=%x funcoff=%x next=%x size=%d\n", name, i, entryoff, funcoff, next, int(next)-int(entryoff))
			fmt.Printf("  _func first bytes=%x\n", fn[:64])
		}
	}
}
