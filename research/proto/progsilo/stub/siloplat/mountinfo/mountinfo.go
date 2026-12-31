// Package mountinfo is the compile-time API of the platform module myos/siloplat/mountinfo.
package mountinfo

func CheckCrossDevice(paths []string) error { return nil }
func IsLikelyMountPoint(path string) bool   { return false }
