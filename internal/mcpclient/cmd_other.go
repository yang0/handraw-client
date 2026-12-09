//go:build !windows

package mcpclient

import "os/exec"

func configureCommand(cmd *exec.Cmd) {}
