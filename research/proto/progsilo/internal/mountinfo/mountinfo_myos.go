// MyOS crossos adapter: the crossos build runs the Windows behaviour of this
// package. The OS-specific implementation lives in the platform module
// myos/siloplat (built with `GOOS=myos go build -myoshost=windows`); this file
// only forwards to it. Upstream Windows/unix files are unchanged.

//go:build myos

package mountinfo

import plat "myos/siloplat/mountinfo"

func CheckCrossDevice(paths []string) error { return plat.CheckCrossDevice(paths) }

func IsLikelyMountPoint(path string) bool { return plat.IsLikelyMountPoint(path) }
