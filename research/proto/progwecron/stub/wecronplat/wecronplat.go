// Package wecronplat is the compile-time API of the Windows platform module
// myos/wecronplat (built with `GOOS=myos go build -myoshost=windows`). The
// platform module links the OS-specific SQLite database/sql driver
// (modernc.org/sqlite + its Windows libc) and registers it as "sqlite" in the
// host process's database/sql registry when its package init runs.
//
// The crossos application myos/wecron imports this package (blank import) so
// the build records the module dependency myos/wecronplat and the loader
// requires the platform module to be loaded before the application.
package wecronplat

// Driver is the database/sql driver name registered by the platform module
// (modernc.org/sqlite is vendored there under the private name "wecronsqlite").
const Driver = "wecronsqlite"

// ToMP3 converts amr/any audio to mp3 with the platform's ffmpeg helper.
// The stub body is never linked into the crossos image: myos/wecronplat is an
// external module of myos/wecron, so the call binds to the loaded platform
// module's exported symbol myos/wecronplat.ToMP3 at load time.
func ToMP3(in []byte) []byte { return nil }
