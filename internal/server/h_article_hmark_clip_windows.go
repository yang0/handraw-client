//go:build windows

package server

import (
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

const cfUnicodeTextClip = 13

var (
	modUser32ClipRead   = syscall.NewLazyDLL("user32.dll")
	modKernel32ClipRead = syscall.NewLazyDLL("kernel32.dll")
	procOpenClipRead    = modUser32ClipRead.NewProc("OpenClipboard")
	procCloseClipRead   = modUser32ClipRead.NewProc("CloseClipboard")
	procGetClipDataRead = modUser32ClipRead.NewProc("GetClipboardData")
	procGlobalLockRead  = modKernel32ClipRead.NewProc("GlobalLock")
	procGlobalUnlockRd  = modKernel32ClipRead.NewProc("GlobalUnlock")
	procGlobalSizeRead  = modKernel32ClipRead.NewProc("GlobalSize")
	procRtlMoveMemoryRd = modKernel32ClipRead.NewProc("RtlMoveMemory")
)

// readOSClipboardTextQuick reads plain Unicode text currently on the Windows clipboard
// without spawning subprocesses, returning "" if unavailable or non-text.
func readOSClipboardTextQuick() string {
	r, _, _ := procOpenClipRead.Call(0)
	if r == 0 {
		return ""
	}
	defer procCloseClipRead.Call()

	hData, _, _ := procGetClipDataRead.Call(cfUnicodeTextClip)
	if hData == 0 {
		return ""
	}
	sizeBytes, _, _ := procGlobalSizeRead.Call(hData)
	if sizeBytes == 0 || sizeBytes > 1<<20 {
		return ""
	}
	ptr, _, _ := procGlobalLockRead.Call(hData)
	if ptr == 0 {
		return ""
	}
	defer procGlobalUnlockRd.Call(hData)

	maxUnits := int(sizeBytes / 2)
	if maxUnits == 0 {
		return ""
	}
	raw := make([]uint16, maxUnits)
	_, _, _ = procRtlMoveMemoryRd.Call(uintptr(unsafe.Pointer(&raw[0])), ptr, uintptr(maxUnits*2))
	n := 0
	for n < len(raw) && raw[n] != 0 {
		n++
	}
	return strings.TrimSpace(string(utf16.Decode(raw[:n])))
}
