//go:build !windows

package viral

import "os/exec"

func hideCmdWindow(_ *exec.Cmd) {}
