//go:build !windows

package desktop

import "errors"

// StartFileDragOS is currently implemented via native OLE DoDragDrop on Windows;
// non-Windows builds fall back to HTML5 DownloadURL drag in the UI.
func StartFileDragOS(_ string) (bool, error) {
	return false, errors.New("native file drag unsupported on this platform")
}
