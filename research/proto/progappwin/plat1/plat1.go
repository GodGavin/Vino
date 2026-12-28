// Package plat1 is the compile-time contract stub of the host=windows
// platform module myos/plat1. The crossos app is compiled GOOS=myos against
// this OS-neutral stub; the real implementation is loaded at runtime from
// plat1-win-meta.myx (a native host=windows module).
package plat1

// Who is provided by the platform module (host=windows).
func Who() string { return "contract-stub" }
