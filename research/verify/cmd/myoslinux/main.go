package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

func callAdd(fn uintptr, a, b int) int

func alignUp(x, a int) int { return (x + a - 1) &^ (a - 1) }

type section struct {
	name  string
	flags uint32
	data  []byte
}
type symbol struct {
	name    string
	section uint32
	offset  uint64
	size    uint64
	kind    uint32
	abi     uint32
}
type reloc struct {
	section   uint32
	offset    uint64
	typ       uint32
	symIndex  uint32
	importIdx uint32
	addend    int64
}

func readString(b []byte, off *int) string {
	n := int(binary.LittleEndian.Uint32(b[*off:]))
	*off += 4
	s := string(b[*off : *off+n])
	*off += n
	return s
}

func main() {
	image := "/mod1-portable.myx"
	if len(os.Args) > 1 {
		image = os.Args[1]
	}
	b, err := os.ReadFile(image)
	if err != nil {
		fmt.Printf("linux-load-error: %v\n", err)
		time.Sleep(2 * time.Second)
		return
	}
	if len(b) < 28 || string(b[:4]) != "MYXP" {
		fmt.Println("linux-load-error: bad image magic")
		time.Sleep(2 * time.Second)
		return
	}
	off := 4
	version := binary.LittleEndian.Uint32(b[off:])
	off += 4
	sectionCount := int(binary.LittleEndian.Uint32(b[off:]))
	off += 4
	symbolCount := int(binary.LittleEndian.Uint32(b[off:]))
	off += 4
	importCount := int(binary.LittleEndian.Uint32(b[off:]))
	off += 4
	relocCount := int(binary.LittleEndian.Uint32(b[off:]))
	off += 4
	entryIndex := int(binary.LittleEndian.Uint32(b[off:]))
	off += 4
	if version != 1 {
		fmt.Println("linux-load-error: unsupported version")
		time.Sleep(2 * time.Second)
		return
	}
	sections := make([]section, 0, sectionCount)
	symbols := make([]symbol, 0, symbolCount)
	imports := make([]string, 0, importCount)
	rels := make([]reloc, 0, relocCount)
	target := "portable"
	for off+8 <= len(b) {
		tag := binary.LittleEndian.Uint32(b[off:])
		off += 4
		n := int(binary.LittleEndian.Uint32(b[off:]))
		off += 4
		p := b[off : off+n]
		off += n
		switch tag {
		case 1:
			po := 0
			name := readString(p, &po)
			flags := binary.LittleEndian.Uint32(p[po:])
			po += 4
			dn := int(binary.LittleEndian.Uint32(p[po:]))
			po += 4
			d := append([]byte(nil), p[po:po+dn]...)
			sections = append(sections, section{name: name, flags: flags, data: d})
		case 2:
			po := 0
			name := readString(p, &po)
			sec := binary.LittleEndian.Uint32(p[po:])
			po += 4
			soff := binary.LittleEndian.Uint64(p[po:])
			po += 8
			ssize := binary.LittleEndian.Uint64(p[po:])
			po += 8
			kind := binary.LittleEndian.Uint32(p[po:])
			po += 4
			abi := binary.LittleEndian.Uint32(p[po:])
			symbols = append(symbols, symbol{name: name, section: sec, offset: soff, size: ssize, kind: kind, abi: abi})
		case 3:
			po := 0
			name := readString(p, &po)
			imports = append(imports, name)
		case 4:
			po := 0
			sec := binary.LittleEndian.Uint32(p[po:])
			po += 4
			roff := binary.LittleEndian.Uint64(p[po:])
			po += 8
			typ := binary.LittleEndian.Uint32(p[po:])
			po += 4
			si := binary.LittleEndian.Uint32(p[po:])
			po += 4
			ii := binary.LittleEndian.Uint32(p[po:])
			po += 4
			add := int64(binary.LittleEndian.Uint64(p[po:]))
			rels = append(rels, reloc{section: sec, offset: roff, typ: typ, symIndex: si, importIdx: ii, addend: add})
		case 5:
			po := 0
			target = readString(p, &po)
		}
	}
	if target != "portable" && target != runtime.GOOS+"/"+runtime.GOARCH {
		fmt.Printf("linux-load-error: target mismatch image=%q host=%s/%s\n", target, runtime.GOOS, runtime.GOARCH)
		time.Sleep(2 * time.Second)
		return
	}
	if len(imports) != 0 {
		fmt.Printf("linux-load-error: imports=%d not supported in this minimal Linux host\n", len(imports))
		time.Sleep(2 * time.Second)
		return
	}
	if len(sections) < 2 {
		fmt.Println("linux-load-error: missing text/data")
		time.Sleep(2 * time.Second)
		return
	}
	text := sections[0].data
	data := sections[1].data
	dataOff := alignUp(len(text), 16)
	total := dataOff + alignUp(len(data), 16) + 4096
	mem, err := syscall.Mmap(-1, 0, total, syscall.PROT_READ|syscall.PROT_WRITE|syscall.PROT_EXEC, syscall.MAP_PRIVATE|syscall.MAP_ANONYMOUS)
	if err != nil {
		fmt.Printf("linux-load-error: mmap: %v\n", err)
		time.Sleep(2 * time.Second)
		return
	}
	base := uintptr(unsafe.Pointer(&mem[0]))
	copy(mem[:len(text)], text)
	copy(mem[dataOff:dataOff+len(data)], data)
	symAddr := make([]uintptr, len(symbols))
	for i, s := range symbols {
		switch s.section {
		case 0:
			symAddr[i] = base + uintptr(s.offset)
		case 1:
			symAddr[i] = base + uintptr(dataOff) + uintptr(s.offset)
		}
	}
	for _, r := range rels {
		if r.symIndex == 0xffffffff || int(r.symIndex) >= len(symAddr) {
			fmt.Println("linux-load-error: external reloc not supported")
			time.Sleep(2 * time.Second)
			return
		}
		targetAddr := symAddr[r.symIndex]
		site := base + uintptr(r.offset)
		switch r.typ {
		case 7, 14:
			disp := int64(targetAddr) + r.addend - int64(site+4)
			*(*int32)(unsafe.Pointer(site)) = int32(disp)
		case 1:
			*(*uint64)(unsafe.Pointer(site)) = uint64(targetAddr) + uint64(r.addend)
		default:
			fmt.Printf("linux-load-error: reloc type %d\n", r.typ)
			time.Sleep(2 * time.Second)
			return
		}
	}
	if entryIndex < 0 || entryIndex >= len(symAddr) {
		fmt.Println("linux-load-error: bad entry")
		time.Sleep(2 * time.Second)
		return
	}
	fmt.Printf("linux-host target=%q func=%q base=%x\n", target, symbols[entryIndex].name, base)
	fmt.Printf("linux-add(20,22)=%d\n", callAdd(symAddr[entryIndex], 20, 22))
	fmt.Println("linux-portable-ok")
	syscall.Sync()
	if err := syscall.Reboot(syscall.LINUX_REBOOT_CMD_POWER_OFF); err != nil {
		fmt.Printf("linux-reboot-error: %v\n", err)
	}
	for {
		time.Sleep(time.Second)
	}
}
