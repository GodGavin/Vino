// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	_ "iter"
	"unsafe"
	"crypto/pbkdf2"
	"hash"
	"image/color"
)

// Force the host to link (and export in the host manifest) stdlib pieces that
// OS-target native modules can reference even though the host itself does not
// call them:
//   - image/color's init task (modules importing image/color expect the host
//     to run its init and export "image/color..inittask");
//   - the pbkdf2 generic instantiated with hash.Hash: native modules such as
//     MinIO call crypto/internal/fips140/pbkdf2.Key[hash.Hash]; the shape
//     instantiation symbol is generated per linkage, so the host has to
//     instantiate the same shape for the module import to resolve.
var _ = pbkdf2.Key[hash.Hash]
var _ = color.RGBA{}

// Force the host to export the coroutine-switch helper that the copied generic
// bodies of iter.Pull reference ("iter.coroswitch"); in this toolchain it is a
// linkname alias of runtime.coroswitch, so the host defines it under the
// iter.coroswitch name and forwards to the runtime implementation.
//
//go:linkname myosIterCoroswitch iter.coroswitch
func myosIterCoroswitch(c unsafe.Pointer) { myosRuntimeCoroswitch(c) }

//go:linkname myosRuntimeCoroswitch runtime.coroswitch
func myosRuntimeCoroswitch(c unsafe.Pointer)

//go:linkname myosIterNewcoro iter.newcoro
func myosIterNewcoro(f func(unsafe.Pointer)) unsafe.Pointer { return myosRuntimeNewcoro(f) }

//go:linkname myosRuntimeNewcoro runtime.newcoro
func myosRuntimeNewcoro(f func(unsafe.Pointer)) unsafe.Pointer
