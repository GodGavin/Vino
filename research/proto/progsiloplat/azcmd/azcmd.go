// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azcmd

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func BuildCmd(ctx context.Context, credName, command string) (*exec.Cmd, error) {
	dir := os.Getenv("SYSTEMROOT")
	if dir == "" {
		return nil, errors.New(`environment variable "SYSTEMROOT" has no value`)
	}
	cmd := exec.CommandContext(ctx, "cmd.exe")
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: "/c " + command}
	return cmd, nil
}
