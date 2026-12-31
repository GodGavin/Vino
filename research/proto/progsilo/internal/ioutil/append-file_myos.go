// MyOS crossos adapter: AppendFile needs the OS open flags (osflags.O_APPEND|osflags.O_CREATE),
// which are not part of the portable crossos os contract. The Windows
// implementation lives verbatim in the platform module myos/siloplat/ioutil;
// this forwards to it. Upstream files are unchanged.

//go:build myos

package ioutil

import (
)

import plat "myos/siloplat/ioutil"

func AppendFile(dst string, src string, osync bool) error {
	return plat.AppendFile(dst, src, osync)
}
