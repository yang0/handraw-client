//go:build windows

package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsDesktopShortcutCreateSkipRepairAndSameDirGuard(t *testing.T) {
	root := t.TempDir()
	appDir := filepath.Join(root, "app")
	deskDir := filepath.Join(root, "Desktop")
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(deskDir, 0o755); err != nil {
		t.Fatal(err)
	}

	exePath := filepath.Join(appDir, "handraw.exe")
	if err := os.WriteFile(exePath, []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. First run: no shortcut on Desktop -> creates canonical .lnk pointing to exePath.
	created, err := ensureWindowsDesktopShortcutInDir(exePath, deskDir, []string{deskDir})
	if err != nil {
		t.Fatalf("first create failed: %v", err)
	}
	if !created {
		t.Fatalf("expected shortcut to be created on first run")
	}
	lnkPath := filepath.Join(deskDir, DesktopShortcutName+".lnk")
	target, err := readWindowsLnkTarget(lnkPath)
	if err != nil {
		t.Fatalf("readWindowsLnkTarget failed: %v", err)
	}
	if !isSamePathCI(target, exePath) {
		t.Fatalf("shortcut target = %q, want %q", target, exePath)
	}

	// 2. Subsequent check when shortcut already exists and target is valid -> no-op.
	created2, err := ensureWindowsDesktopShortcutInDir(exePath, deskDir, []string{deskDir})
	if err != nil {
		t.Fatalf("second check failed: %v", err)
	}
	if created2 {
		t.Fatalf("expected no-op when valid shortcut already exists")
	}

	// 3. Broken shortcut pointing to a deleted old exe -> repaired in place on update check.
	staleExe := filepath.Join(root, "old-install", "handraw.exe")
	if err := createWindowsLnk(lnkPath, staleExe, filepath.Dir(staleExe), DesktopShortcutDescription); err != nil {
		t.Fatalf("seed stale lnk failed: %v", err)
	}
	repaired, err := ensureWindowsDesktopShortcutInDir(exePath, deskDir, []string{deskDir})
	if err != nil {
		t.Fatalf("repair check failed: %v", err)
	}
	if !repaired {
		t.Fatalf("expected stale shortcut to be repaired")
	}
	targetAfterRepair, err := readWindowsLnkTarget(lnkPath)
	if err != nil {
		t.Fatalf("read repaired target failed: %v", err)
	}
	if !isSamePathCI(targetAfterRepair, exePath) {
		t.Fatalf("repaired target = %q, want %q", targetAfterRepair, exePath)
	}

	// 4. Custom-named shortcut pointing to the same exe -> respected, no duplicate created.
	if err := os.Remove(lnkPath); err != nil {
		t.Fatal(err)
	}
	customLnk := filepath.Join(deskDir, "我的手绘风.lnk")
	if err := createWindowsLnk(customLnk, exePath, appDir, "custom"); err != nil {
		t.Fatalf("create custom lnk failed: %v", err)
	}
	createdCustom, err := ensureWindowsDesktopShortcutInDir(exePath, deskDir, []string{deskDir})
	if err != nil {
		t.Fatalf("custom check failed: %v", err)
	}
	if createdCustom {
		t.Fatalf("expected custom shortcut pointing to same exe to prevent duplicate")
	}
	if fileExists(lnkPath) {
		t.Fatalf("unexpected duplicate canonical shortcut created alongside custom shortcut")
	}

	// 5. Executable placed directly on Desktop -> skip creating a shortcut next to itself.
	deskExe := filepath.Join(deskDir, "handraw.exe")
	if err := os.Remove(customLnk); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(deskExe, []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	createdSameDir, err := ensureWindowsDesktopShortcutInDir(deskExe, deskDir, []string{deskDir})
	if err != nil {
		t.Fatalf("same-dir check failed: %v", err)
	}
	if createdSameDir || fileExists(lnkPath) {
		t.Fatalf("expected no shortcut when executable itself lives on Desktop")
	}
}
