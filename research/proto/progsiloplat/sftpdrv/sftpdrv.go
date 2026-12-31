// Package sftpdrv exposes the Win32 call used by pkg/sftp server_windows.go.
package sftpdrv

import "golang.org/x/sys/windows"

func GetLogicalDrives() (uint32, error) { return windows.GetLogicalDrives() }
