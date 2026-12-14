//go:build windows

package desktop

import (
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const windowsRunKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`

func readWindowsRunValue() (val string, exists bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, windowsRunKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(AutoStartRegistryValue)
	if err != nil {
		return "", false
	}
	return v, true
}

func setAutoStartOS(enabled bool, exePath string) error {
	// Read-only pre-check avoids opening CurrentVersion\Run with SET_VALUE on
	// every launch when already in the desired state, preventing Windows AV/HIPS
	// false positives (#530).
	curVal, exists := readWindowsRunValue()
	if !enabled {
		if !exists {
			return nil
		}
		k, err := registry.OpenKey(registry.CURRENT_USER, windowsRunKeyPath, registry.SET_VALUE)
		if err != nil {
			if errors.Is(err, registry.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("打开开机启动注册表项失败：%w", err)
		}
		defer k.Close()
		if err := k.DeleteValue(AutoStartRegistryValue); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return fmt.Errorf("关闭开机自启失败：%w", err)
		}
		return nil
	}

	want := formatWindowsRunCommand(exePath)
	if exists && strings.EqualFold(strings.TrimSpace(curVal), strings.TrimSpace(want)) {
		return nil
	}

	k, _, err := registry.CreateKey(registry.CURRENT_USER, windowsRunKeyPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("写入开机启动注册表项失败：%w", err)
	}
	defer k.Close()
	if err := k.SetStringValue(AutoStartRegistryValue, want); err != nil {
		return fmt.Errorf("开启开机自启失败：%w", err)
	}
	return nil
}
