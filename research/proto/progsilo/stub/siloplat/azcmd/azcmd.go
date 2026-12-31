// Package azcmd is the compile-time API of the platform module myos/siloplat/azcmd.
package azcmd

import (
	"context"
	"os/exec"
)

func BuildCmd(ctx context.Context, credName, command string) (*exec.Cmd, error) { return nil, nil }