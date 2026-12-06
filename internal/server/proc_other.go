//go:build !windows

package server

import "os/exec"

func hideSubprocessWindow(cmd *exec.Cmd) {}
