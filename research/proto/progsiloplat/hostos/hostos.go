// Package hostos exposes the host operating system to crossos modules.
// runtime.GOOS in a GOOS=myos module is the compile-time module target "myos";
// runtime branches in portable application code need the real host OS, which
// the platform module knows (it is built for the host personality).
package hostos

import "runtime"

// GOOS is the host operating system ("windows" for this platform module).
var GOOS = runtime.GOOS

// GOARCH is the host architecture.
const GOARCH = runtime.GOARCH
