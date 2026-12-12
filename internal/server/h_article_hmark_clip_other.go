//go:build !windows

package server

import (
	"os/exec"
	"runtime"
	"strings"
)

func readOSClipboardTextQuick() string {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("pbpaste")
	default:
		cmd = exec.Command("xclip", "-o", "-selection", "clipboard")
	}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
