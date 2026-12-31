package main

import (
	"fmt"
	"reflect"
)

func main() {
	v := reflect.ValueOf(42)
	fmt.Printf("%d %q %d\n", v.Int(), v.String(), int(v.Int())+len(v.String()))
}
