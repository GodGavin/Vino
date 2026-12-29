// Package mod85 holds the module's types so they keep a module package path
// (myos/mod85/mod85): the runtime shares a module package's named types and
// itabs across hot-update generations of the same module.
package mod85

import (
	"reflect"
	"unsafe"
)

type I interface{ M() int }

type T struct{ V int }

func (t T) M() int { return t.V }

func Run() int {
	t := reflect.TypeOf(T{})
	return int((*[2]uintptr)(unsafe.Pointer(&t))[1])
}

func Type() int { return Run() }

func Itab() int {
	var i I = T{V: 7}
	return int((*[2]uintptr)(unsafe.Pointer(&i))[0])
}
