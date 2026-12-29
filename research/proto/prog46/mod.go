package main

type I interface {
	M() int
}

var global I

func Run() int {
	return global.M()
}
