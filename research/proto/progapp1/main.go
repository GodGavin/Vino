// myos/app1 is a normal Go program (entry main.main). Its import of
// myos/dep1 comes from the separate Go module myos/dep1, so the image records
// myos/dep1 as a module dependency; at load time the import binds to the
// loaded myos/dep1 module's exported symbols.
package main

func main() { Run() }
