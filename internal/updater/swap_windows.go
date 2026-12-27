//go:build windows

package updater

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// replaceFile atomically moves from over to with MOVEFILE_WRITE_THROUGH so the
// rename is durable on disk when it returns (prevents empty/corrupt exe on power cut, #954).
func replaceFile(from, to string) error {
	f, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	t, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	if err := windows.MoveFileEx(f, t, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}

// syncDir is a no-op on Windows because MOVEFILE_WRITE_THROUGH flushes the rename.
func syncDir(string) {}

// policyRefused reports whether Windows code integrity refused to run a binary:
// AppLocker/SRP (1260) or ERROR_SYSTEM_INTEGRITY_* (4550..4599, Smart App Control / WDAC).
func policyRefused(err error) bool {
	var n syscall.Errno
	if !errors.As(err, &n) {
		return false
	}
	return n == 1260 || (n >= 4550 && n < 4600)
}
