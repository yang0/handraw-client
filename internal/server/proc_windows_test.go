//go:build windows

package server

import (
	"os/exec"
	"testing"
)

func TestHideSubprocessWindowSetsCreateNoWindow(t *testing.T) {
	cmd := exec.Command("powershell", "-NoProfile", "-Command", "echo ok")
	hideSubprocessWindow(cmd)
	if cmd.SysProcAttr == nil {
		t.Fatalf("expected SysProcAttr to be initialized")
	}
	if !cmd.SysProcAttr.HideWindow {
		t.Fatalf("expected HideWindow=true")
	}
	if cmd.SysProcAttr.CreationFlags&createNoWindowFlag == 0 {
		t.Fatalf("expected CREATE_NO_WINDOW (0x08000000) flag, got 0x%x", cmd.SysProcAttr.CreationFlags)
	}
}
