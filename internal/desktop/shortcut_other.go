//go:build !windows && !darwin

package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func linuxDesktopDir() (string, error) {
	if v := strings.TrimSpace(os.Getenv("XDG_DESKTOP_DIR")); v != "" {
		return filepath.Clean(v), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", fmt.Errorf("无法定位桌面目录：%w", err)
	}
	return filepath.Join(home, "Desktop"), nil
}

func ensureDesktopShortcutOS(exePath string) (bool, error) {
	desktopDir, err := linuxDesktopDir()
	if err != nil {
		return false, err
	}
	if isSamePathCI(filepath.Dir(exePath), desktopDir) {
		return false, nil
	}
	if st, err := os.Stat(desktopDir); err != nil || !st.IsDir() {
		return false, nil
	}
	for _, base := range knownShortcutBaseNames {
		if _, err := os.Stat(filepath.Join(desktopDir, base+".desktop")); err == nil {
			return false, nil
		}
	}
	p := filepath.Join(desktopDir, "handraw-client.desktop")
	if err := os.WriteFile(p, []byte(renderLinuxDesktopShortcut(exePath)), 0o755); err != nil {
		return false, fmt.Errorf("写入桌面快捷方式失败：%w", err)
	}
	return true, nil
}
