package main

import (
	"bytes"
	"cmd/internal/goobj"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

func callAdd(fn uintptr, a, b int) int

func extractObject(b []byte) ([]byte, error) {
	if !bytes.HasPrefix(b, []byte("!<arch>\n")) {
		return b, nil
	}
	off := 8
	for off+60 <= len(b) {
		h := b[off : off+60]
		name := string(bytes.TrimSpace(h[:16]))
		sizeField := string(bytes.TrimSpace(h[48:58]))
		var size int
		if _, err := fmt.Sscanf(sizeField, "%d", &size); err != nil {
			return nil, err
		}
		data := b[off+60 : off+60+size]
		if name == "_go_.o" || bytes.HasPrefix(data, []byte("go object ")) && name != "__.PKGDEF" {
			if i := bytes.IndexByte(data, '\n'); i >= 0 {
				data = data[i+1:]
			}
			markers := 0
			for i := 0; i+2 < len(data); i++ {
				if data[i] == '\n' && data[i+1] == '$' && data[i+2] == '$' {
					markers++
				}
				if data[i] == '\n' && data[i+1] == '!' && data[i+2] == '\n' && markers%2 == 0 {
					return data[i+3:], nil
				}
			}
			return nil, fmt.Errorf("export data terminator not found")
		}
		off += 60 + size
		if off%2 != 0 {
			off++
		}
	}
	return nil, fmt.Errorf("no Go object member found")
}

func findSymbol(r *goobj.Reader, want string) (uint32, bool) {
	for i := uint32(0); i < uint32(r.NSym()); i++ {
		if r.Sym(i).Name(r) == want {
			return i, true
		}
	}
	return 0, false
}

func main() {
	b, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	obj, err := extractObject(b)
	if err != nil {
		panic(err)
	}
	r := goobj.NewReaderFromBytes(obj, true)
	if r == nil {
		panic("cannot read Go object")
	}
	fmt.Printf("fingerprint=%x symbols=%d\n", r.Fingerprint(), r.NSym())
	idx, ok := findSymbol(r, "myos/mod.Add")
	if !ok {
		panic("myos/mod.Add not found")
	}
	s := r.Sym(idx)
	code := r.Data(idx)
	fmt.Printf("symbol=%q type=%d abi=%d size=%d code=%x relocs=%d\n",
		s.Name(r), s.Type(), s.ABI(), s.Siz(), code, r.NReloc(idx))
	if r.NReloc(idx) != 0 {
		panic("prototype only supports functions without relocations")
	}
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	virtualAlloc := kernel32.NewProc("VirtualAlloc")
	virtualProtect := kernel32.NewProc("VirtualProtect")
	const (
		memCommitReserve = 0x3000
		pageReadWrite    = 0x04
		pageExecuteRead  = 0x20
		pageExecuteRW    = 0x40
	)
	addr, _, err := virtualAlloc.Call(0, uintptr(len(code)), memCommitReserve, pageExecuteRW)
	if addr == 0 {
		panic(fmt.Sprintf("VirtualAlloc failed: %v", err))
	}
	dst := unsafe.Slice((*byte)(unsafe.Pointer(addr)), len(code))
	copy(dst, code)
	var old uintptr
	okp, _, err := virtualProtect.Call(addr, uintptr(len(code)), pageExecuteRead, uintptr(unsafe.Pointer(&old)))
	if okp == 0 {
		panic(fmt.Sprintf("VirtualProtect failed: %v", err))
	}
	result := callAdd(addr, 20, 22)
	fmt.Printf("callAdd(20,22)=%d (want 42)\n", result)
}
