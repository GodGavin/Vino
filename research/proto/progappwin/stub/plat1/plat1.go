// Package plat1 is the compile-time API of the OS-specific platform module
// myos/plat1 (the real module is built with -myoshost=windows). The crossos
// appwin is compiled against this OS-neutral stub; at load time its import
// binds to the loaded platform module's exported symbol.
package plat1

// Who is provided by the platform module (host=windows).
func Who() string { return "" }
