//go:build !windows

package dshbridge

import (
	"os"
	"os/exec"
	"sync"
	"syscall"
)

func hideWindow(cmd *exec.Cmd) {}

func prepareSidecarCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid: true,
	}
}

type procGuard struct {
	mu     sync.Mutex
	pgid   int
	closed bool
}

func attachSidecarProcess(cmd *exec.Cmd) *procGuard {
	if cmd == nil || cmd.Process == nil || cmd.Process.Pid <= 0 {
		return nil
	}
	return &procGuard{pgid: cmd.Process.Pid}
}

func (g *procGuard) Terminate() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	pgid := g.pgid
	closed := g.closed
	g.mu.Unlock()
	if closed || pgid <= 0 {
		return false
	}
	err := syscall.Kill(-pgid, syscall.SIGKILL)
	return err == nil || err == syscall.ESRCH
}

func (g *procGuard) Close() {
	if g == nil {
		return
	}
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return
	}
	g.closed = true
	pgid := g.pgid
	g.mu.Unlock()
	if pgid > 0 {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	}
}

func killProcessTree(proc *os.Process, guard *procGuard) {
	if guard != nil && guard.Terminate() {
		return
	}
	if proc == nil {
		return
	}
	if proc.Pid > 0 {
		if err := syscall.Kill(-proc.Pid, syscall.SIGKILL); err == nil || err == syscall.ESRCH {
			return
		}
	}
	_ = proc.Kill()
}
