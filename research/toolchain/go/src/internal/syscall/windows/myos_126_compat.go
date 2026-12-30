// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package windows

// Definitions ported from Go 1.27 for the internal/poll readWriteLock and
// file-completion-notification fix (Go 1.26 does not define them).

const (
	SO_PROTOCOL_INFOW                       = 0x2005
	FileIoCompletionNotificationInformation = 41
)

// FILE_IO_COMPLETION_NOTIFICATION_INFORMATION is the FileIoCompletionNotificationInformation
// file information class payload.
type FILE_IO_COMPLETION_NOTIFICATION_INFORMATION struct {
	Flags uint32
}
