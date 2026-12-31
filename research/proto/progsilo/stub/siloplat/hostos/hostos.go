// Package hostos is the compile-time API of the platform module myos/siloplat/hostos.
package hostos

// GOOS is the host operating system (bound to the loaded platform module).
var GOOS string

// GOARCH is the host architecture.
const GOARCH = "amd64"
