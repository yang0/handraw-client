//go:build darwin

package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func enclosingMacAppBundle(exePath string) string {
	cur := filepath.Clean(strings.TrimSpace(exePath))
	for {
		if strings.HasSuffix(strings.ToLower(cur), ".app") {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur || parent == "" || parent == "." {
			return ""
		}
		cur = parent
	}
}

func ensureDesktopShortcutOS(exePath string) (bool, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return false, fmt.Errorf("无法定位用户目录：%w", err)
	}
	desktopDir := filepath.Join(home, "Desktop")
	return ensureMacDesktopShortcutInDir(exePath, desktopDir)
}

func ensureMacDesktopShortcutInDir(exePath, desktopDir string) (bool, error) {
	bundle := enclosingMacAppBundle(exePath)
	if bundle == "" {
		return false, nil
	}
	if isSamePathCI(filepath.Dir(bundle), desktopDir) {
		return false, nil
	}
	if st, err := os.Stat(desktopDir); err != nil || !st.IsDir() {
		return false, nil
	}

	candidates := []string{
		filepath.Join(desktopDir, DesktopShortcutName+".app"),
		filepath.Join(desktopDir, filepath.Base(bundle)),
		filepath.Join(desktopDir, "手绘风.app"),
		filepath.Join(desktopDir, "Handraw.app"),
	}
	for _, cand := range candidates {
		if _, err := os.Lstat(cand); err == nil {
			// If it's a valid symlink or real item, keep it; repair only a dangling symlink.
			if _, sErr := os.Stat(cand); sErr == nil {
				return false, nil
			}
			_ = os.Remove(cand)
		}
	}

	targetLink := filepath.Join(desktopDir, DesktopShortcutName+".app")
	if err := os.Symlink(bundle, targetLink); err != nil {
		return false, fmt.Errorf("创建桌面快捷方式失败：%w", err)
	}
	return true, nil
}
