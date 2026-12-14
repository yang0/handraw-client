//go:build windows && !nogui

package desktop

import (
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const handrawSchemeKeyPath = `Software\Classes\handraw`

func schemeCommandFor(exe string) string {
	return `"` + exe + `" "%1"`
}

func schemeIconFor(exe string) string {
	return `"` + exe + `",0`
}

// isSchemeRegistered checks with read-only QUERY_VALUE access whether handraw://
// is already registered for exe, so repeated launches never open HKCU\Software\Classes
// for write (reducing Windows AV/HIPS false positives, #530).
func isSchemeRegistered(exe string) bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, handrawSchemeKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	_, _, protoErr := k.GetStringValue("URL Protocol")
	k.Close()
	if protoErr != nil {
		return false
	}
	cmdKey, err := registry.OpenKey(registry.CURRENT_USER, handrawSchemeKeyPath+`\shell\open\command`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	gotCmd, _, cmdErr := cmdKey.GetStringValue("")
	cmdKey.Close()
	if cmdErr != nil || !strings.EqualFold(strings.TrimSpace(gotCmd), strings.TrimSpace(schemeCommandFor(exe))) {
		return false
	}
	iconKey, err := registry.OpenKey(registry.CURRENT_USER, handrawSchemeKeyPath+`\DefaultIcon`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	gotIcon, _, iconErr := iconKey.GetStringValue("")
	iconKey.Close()
	return iconErr == nil && strings.EqualFold(strings.TrimSpace(gotIcon), strings.TrimSpace(schemeIconFor(exe)))
}

// registerScheme registers handraw:// deep links under HKCU for OAuth/browser callbacks.
func registerScheme() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if isSchemeRegistered(exe) {
		return nil
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, handrawSchemeKeyPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	_ = k.SetStringValue("", "URL:handraw")
	_ = k.SetStringValue("URL Protocol", "")
	if icon, _, err := registry.CreateKey(k, `DefaultIcon`, registry.SET_VALUE); err == nil {
		_ = icon.SetStringValue("", schemeIconFor(exe))
		icon.Close()
	}
	cmd, _, err := registry.CreateKey(k, `shell\open\command`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer cmd.Close()
	return cmd.SetStringValue("", schemeCommandFor(exe))
}
