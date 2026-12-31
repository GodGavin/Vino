// Package ntpwin exposes the Windows system-time call used by beevik/ntp.
package ntpwin

import (
	"time"

	"golang.org/x/sys/windows"
)

func GetSystemTime() time.Time {
	var ft windows.Filetime
	windows.GetSystemTimePreciseAsFileTime(&ft)
	return time.Unix(0, ft.Nanoseconds()).UTC()
}
