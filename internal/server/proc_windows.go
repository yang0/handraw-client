//go:build windows

package server

import (
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

const createNoWindowFlag = 0x08000000 // CREATE_NO_WINDOW

func hideSubprocessWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindowFlag
}

// configureCommandProcessTree prevents Go's cmd.Run from hanging indefinitely when a
// child spawns detached grandchildren (e.g. node -> headless Chrome) that inherit
// stdout/stderr handles, and kills the whole process tree on timeout/cancel (#447).
func configureCommandProcessTree(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.WaitDelay = 3 * time.Second
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		kill := exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(cmd.Process.Pid))
		hideSubprocessWindow(kill)
		if err := kill.Run(); err == nil {
			return nil
		}
		return cmd.Process.Kill()
	}
}
