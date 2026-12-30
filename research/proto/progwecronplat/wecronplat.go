// myos/wecronplat is the WeCronGo Windows platform module: the only part of
// WeCronGo that is OS-specific. It links the pure-Go SQLite driver
// (modernc.org/sqlite and its Windows libc/syscall layer: modernc.org/libc,
// go-isatty, go-strftime, x/sys, ...) and registers the "sqlite" driver in
// the host process's database/sql registry when the module's init runs.
//
// The rest of WeCronGo (HTTP server, scheduler, WeChat hook, EOS RAM checker,
// embedded frontend assets, x/image poster rendering, ...) is a crossos
// module (myos/wecron) that depends on this one:
//
//	GOOS=myos go build -myoshost=windows -o modwecronplat-win-meta.myx .
package wecronplat

import (
	"bytes"
	"os"
	"os/exec"

	// Database/sql driver registration (init registers "sqlite").
	_ "modernc.org/sqlite"
)

// Driver is the database/sql driver name this platform module registers
// (modernc.org/sqlite is vendored with the private name "wecronsqlite" so an
// older all-in-one myos/wecron module that registers "sqlite" can be loaded
// at the same time during a hot update).
const Driver = "wecronsqlite"

// ToMP3 converts amr/any audio to mp3 with ffmpeg, returning nil when the
// conversion fails (the caller then uses the original bytes). Spawning a
// child process (os/exec) is OS-specific, so this helper lives in the
// platform module, not in the crossos application.
func ToMP3(in []byte) []byte {
	cmd := exec.Command("ffmpeg", "-i", "pipe:0", "-f", "mp3", "pipe:1")
	cmd.Stdin = bytes.NewReader(in)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return nil
	}
	return out.Bytes()
}
