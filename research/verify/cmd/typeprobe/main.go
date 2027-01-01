package main

import (
	"debug/pe"
	"encoding/binary"
	"fmt"
	"os"
)

func findSymbol(f *pe.File, name string) *pe.Symbol {
	for _, s := range f.Symbols {
		if s.Name == name {
			return s
		}
	}
	panic("symbol not found: " + name)
}
func readSym(f *pe.File, sym *pe.Symbol, n int) []byte {
	s := f.Sections[sym.SectionNumber-1]
	d, err := s.Data()
	if err != nil {
		panic(err)
	}
	off := int(sym.Value)
	if off+n > len(d) {
		panic("out of range")
	}
	return d[off : off+n]
}
func main() {
	f, err := pe.Open(os.Args[1])
	if err != nil {
		panic(err)
	}
	defer f.Close()
	typesSym := findSymbol(f, "runtime.types")
	etypesSym := findSymbol(f, "runtime.etypes")
	types := readSym(f, typesSym, int(etypesSym.Value-typesSym.Value))
	fmt.Printf("types off=%x size=%x\n", typesSym.Value, len(types))
	for _, needle := range []string{"mod6.T", "*mod6.T"} {
		for i := 0; i+len(needle) <= len(types); i++ {
			if string(types[i:i+len(needle)]) == needle {
				fmt.Printf("name %q at off=%x context=%x\n", needle, i, types[i-4:i+len(needle)+2])
			}
		}
	}
	// type:myos/mod6.T object hash 0x54501189, Kind Struct=0x19.
	hash := []byte{0x89, 0x11, 0x50, 0x54}
	for i := 0; i+8 <= len(types); i++ {
		if !(types[i] == hash[0] && types[i+1] == hash[1] && types[i+2] == hash[2] && types[i+3] == hash[3]) {
			continue
		}
		if i < 16 {
			continue
		}
		base := i - 16
		size := binary.LittleEndian.Uint64(types[base:])
		ptr := binary.LittleEndian.Uint64(types[base+8:])
		tflag := types[base+20]
		align := types[base+21]
		kind := types[base+23]
		str := int32(binary.LittleEndian.Uint32(types[base+40:]))
		ptrTo := int32(binary.LittleEndian.Uint32(types[base+44:]))
		fmt.Printf("hash candidate off=%x size=%d ptr=%d tflag=%x align=%d kind=%x str=%x ptrTo=%x\n",
			base, size, ptr, tflag, align, kind, str, ptrTo)
		if size != 0 || ptr != 0 || kind != 0x19 || str <= 0 {
			continue
		}
		nameStart := int(str)
		if nameStart < 0 || nameStart+2 >= len(types) {
			continue
		}
		// name: flags byte, varint length, bytes
		l := int(types[nameStart+1])
		if l == 0 || nameStart+2+l > len(types) {
			continue
		}
		name := string(types[nameStart+2 : nameStart+2+l])
		fmt.Printf("type candidate off=%x size=%d ptr=%d tflag=%x align=%d kind=%x str=%x ptrTo=%x name=%q\n",
			base, size, ptr, tflag, align, kind, str, ptrTo, name)
		fmt.Printf("  desc=%x\n", types[base:base+96])
		fmt.Printf("  nameraw=%x\n", types[nameStart:nameStart+2+l])
		if ptrTo > 0 && int(ptrTo)+48 <= len(types) {
			pb := int(ptrTo)
			psize := binary.LittleEndian.Uint64(types[pb:])
			pkind := types[pb+23]
			pstr := int32(binary.LittleEndian.Uint32(types[pb+40:]))
			fmt.Printf("  ptrTo desc off=%x size=%d kind=%x str=%x first=%x\n", pb, psize, pkind, pstr, types[pb:pb+48])
			if pstr > 0 && int(pstr)+2 < len(types) {
				pl := int(types[int(pstr)+1])
				if int(pstr)+2+pl <= len(types) {
					fmt.Printf("  ptrTo name=%q\n", string(types[int(pstr)+2:int(pstr)+2+pl]))
				}
			}
		}
	}
}
