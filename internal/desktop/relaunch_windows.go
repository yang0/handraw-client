//go:build windows

package desktop

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// startDetachedRelaunch launches the newly updated handraw.exe in a detached
// process group with --wait-pid so it waits for the current process to exit
// completely before initializing single-instance mutex or storage locks (#591).
func startDetachedRelaunch(exe string, waitPID int) error {
	args := []string{}
	if waitPID > 0 {
		args = append(args, WaitPIDArg, strconv.Itoa(waitPID))
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP,
	}
	return cmd.Start()
}

// WaitForPIDExit blocks until pid exits or timeout elapses. It returns true if
// the process has terminated (or was already gone) and false on timeout.
func WaitForPIDExit(pid int, timeout time.Duration) bool {
	if pid <= 0 || pid == os.Getpid() {
		return true
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		// Process already exited or handle cannot be opened.
		return true
	}
	defer windows.CloseHandle(h)

	ms := uint32(windows.INFINITE)
	if timeout > 0 {
		if m := timeout.Milliseconds(); m <= 0 {
			ms = 1
		} else if m < math.MaxUint32 {
			ms = uint32(m)
		}
	}
	event, err := windows.WaitForSingleObject(h, ms)
	return err == nil && event == uint32(windows.WAIT_OBJECT_0)
}
