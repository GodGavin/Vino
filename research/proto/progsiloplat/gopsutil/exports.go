// Package gopsutil is the root of the platform-hosted gopsutil packages; the
// blank import keeps gopsutil/internal/common linked into the platform module.
package gopsutil

import _ "myos/siloplat/gopsutil/internal/common"
