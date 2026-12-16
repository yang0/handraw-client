//go:build !windows

package desktop

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"
)

func startDetachedRelaunch(exe string, waitPID int) error {
	if runtime.GOOS == "darwin" {
		if appBundle := macAppBundlePath(exe); appBundle != "" {
			// Relaunch via LaunchServices after the current process exits so
			// macOS loads the newly replaced .app bundle cleanly and avoids
			// storage.lock collisions (#541).
			cmd := exec.Command("/bin/sh", "-c", `sleep 1; open -n "$1"`, "_", appBundle)
			return cmd.Start()
		}
	}
	args := []string{}
	if waitPID > 0 {
		args = append(args, WaitPIDArg, strconv.Itoa(waitPID))
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

// WaitForPIDExit polls until pid exits or timeout elapses. It returns true if
// the process has terminated (or was already gone) and false on timeout.
func WaitForPIDExit(pid int, timeout time.Duration) bool {
	if pid <= 0 || pid == os.Getpid() {
		return true
	}
	deadline := time.Now().Add(timeout)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return true
		}
		if timeout > 0 && time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}
