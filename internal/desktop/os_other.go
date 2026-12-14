//go:build !windows

package desktop

import (
	"os/exec"
	"runtime"
)

func openBrowserOS(rawURL string) error {
	var cmd *exec.Cmd
	if runtime.GOOS == "darwin" {
		cmd = exec.Command("open", rawURL)
	} else {
		cmd = exec.Command("xdg-open", rawURL)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func windowsExplorer() string { return "" }

func prepareWindowsExplorerCmd(_ *exec.Cmd, _ string, _ bool) {}

func hideDesktopSubprocessWindow(_ *exec.Cmd) {}
