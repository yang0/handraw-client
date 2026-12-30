//go:build windows

package desktop

import "golang.org/x/sys/windows"

const winSWHide = 0

var (
	hideUser32          = windows.NewLazySystemDLL("user32.dll")
	procShowWindowAsync = hideUser32.NewProc("ShowWindowAsync")
)

// hideWindowAsync hides a Win32 window asynchronously via
// ShowWindowAsync(hwnd, SW_HIDE) so cross-thread calls during quit/restart
// never block even if the UI thread is busy or un-pumped (#995).
func hideWindowAsync(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	_, _, _ = procShowWindowAsync.Call(hwnd, winSWHide)
}
