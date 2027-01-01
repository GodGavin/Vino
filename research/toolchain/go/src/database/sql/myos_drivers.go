// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package sql

import (
	"database/sql/driver"
	"unsafe"
)

// MyOSRemovedDriver records a database/sql driver registry entry removed for a
// MyOS module unload, so it can be restored if the unload is refused.
type MyOSRemovedDriver struct {
	Name string
	Itab unsafe.Pointer
	Data unsafe.Pointer
}

// MyOSRemoveDriversInRange removes every registered driver whose dynamic value
// (itab or data pointer) lies inside [lo, hi) - the mapping of the MyOS module
// being unloaded - and returns the removed entries. database/sql has no
// unregister API, so a module that calls sql.Register during init would
// otherwise keep its mapping referenced forever and could never be unloaded.
func MyOSRemoveDriversInRange(lo, hi uintptr) []MyOSRemovedDriver {
	driversMu.Lock()
	defer driversMu.Unlock()
	var removed []MyOSRemovedDriver
	for name, d := range drivers {
		words := *(*[2]unsafe.Pointer)(unsafe.Pointer(&d))
		itab := uintptr(words[0])
		data := uintptr(words[1])
		if (itab >= lo && itab < hi) || (data >= lo && data < hi) {
			removed = append(removed, MyOSRemovedDriver{Name: name, Itab: words[0], Data: words[1]})
			delete(drivers, name)
		}
	}
	return removed
}

// MyOSRestoreDrivers re-registers entries removed by
// MyOSRemoveDriversInRange (used when the unload is refused).
func MyOSRestoreDrivers(removed []MyOSRemovedDriver) {
	if len(removed) == 0 {
		return
	}
	driversMu.Lock()
	defer driversMu.Unlock()
	for _, r := range removed {
		var d driver.Driver
		*(*[2]unsafe.Pointer)(unsafe.Pointer(&d)) = [2]unsafe.Pointer{r.Itab, r.Data}
		drivers[r.Name] = d
	}
}
