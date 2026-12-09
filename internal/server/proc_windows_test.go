//go:build windows

package server

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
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

func TestLocalToolRunCommandDoesNotHangOnDetachedChildOrTimeout(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	vault := t.TempDir()

	// 1. Timeout kills child process tree cleanly and returns promptly (#447).
	start := time.Now()
	out, code, err := srv.localToolRunCommand(context.Background(), vault, `ping -n 30 127.0.0.1`, 5)
	elapsed := time.Since(start)
	if err == nil || code != -1 || !strings.Contains(out, "命令执行超时") {
		t.Fatalf("expected timeout error, got code=%d err=%v out=%s", code, err, out)
	}
	if elapsed > 10*time.Second {
		t.Fatalf("expected timeout to kill process tree promptly (<10s), took %v", elapsed)
	}

	// 2. Main command spawns a background child holding handles then exits 0 -> returns via WaitDelay without hanging.
	start = time.Now()
	out2, code2, err2 := srv.localToolRunCommand(context.Background(), vault, `$p = Start-Process -WindowStyle Hidden -WorkingDirectory $env:TEMP -FilePath ping.exe -ArgumentList '-n','15','127.0.0.1' -PassThru; Write-Output ("MAIN_DONE:" + $p.Id)`, 15)
	elapsed2 := time.Since(start)
	if err2 != nil || code2 != 0 || !strings.Contains(out2, "MAIN_DONE:") {
		t.Fatalf("expected detached child command to return MAIN_DONE cleanly, got code=%d err=%v out=%s", code2, err2, out2)
	}
	// Clean up the test's detached ping process so we leave zero background test processes.
	if idx := strings.Index(out2, "MAIN_DONE:"); idx >= 0 {
		pid := strings.Fields(out2[idx+len("MAIN_DONE:"):])
		if len(pid) > 0 {
			kill := exec.Command("taskkill", "/F", "/PID", strings.TrimSpace(pid[0]))
			hideSubprocessWindow(kill)
			_ = kill.Run()
		}
	}
	if elapsed2 > 9*time.Second {
		t.Fatalf("expected WaitDelay guard to return without waiting 15s for child, took %v", elapsed2)
	}
}
