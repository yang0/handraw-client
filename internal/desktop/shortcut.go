package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// DesktopShortcutName is the user-visible name of the desktop shortcut (#292).
	DesktopShortcutName = "手绘风生图工作台"
	// DesktopShortcutDescription is stored in the shortcut's tooltip/comment field.
	DesktopShortcutDescription = "本地优先的手绘风格创作台 · handraw-style.com"
)

var knownShortcutBaseNames = []string{
	DesktopShortcutName,
	"手绘风",
	"Handraw",
	"handraw-client",
}

// NormalizeShortcutVersion strips a leading "v" and surrounding whitespace so
// "v0.6.37" and "0.6.37" compare identically.
func NormalizeShortcutVersion(v string) string {
	return strings.TrimPrefix(strings.TrimSpace(v), "v")
}

// ShouldCheckDesktopShortcut reports whether desktop shortcut presence should
// be checked for currentVersion given the previously recorded lastCheckedVersion.
// Returns true on first run (lastCheckedVersion == "") and once after every update.
func ShouldCheckDesktopShortcut(currentVersion, lastCheckedVersion string) bool {
	cur := NormalizeShortcutVersion(currentVersion)
	if cur == "" {
		return false
	}
	prev := NormalizeShortcutVersion(lastCheckedVersion)
	return prev != cur
}

// EnsureDesktopShortcut checks whether a desktop shortcut already exists for
// the running application and creates one if missing (or repairs a broken one).
// Temporary executables (such as `go run` or `go test`) are skipped cleanly.
func EnsureDesktopShortcut() (bool, error) {
	exe, err := resolveCurrentExecutable()
	if err != nil {
		return false, err
	}
	if isTempExecutable(exe) {
		return false, nil
	}
	return ensureDesktopShortcutOS(exe)
}

// EnsureDesktopShortcutForVersion ensures the desktop shortcut exists on first
// run and once after each version update, then records currentVersion via saveVersion.
func EnsureDesktopShortcutForVersion(currentVersion, lastCheckedVersion string, saveVersion func(string) error) (bool, error) {
	if !ShouldCheckDesktopShortcut(currentVersion, lastCheckedVersion) {
		return false, nil
	}
	exe, err := resolveCurrentExecutable()
	if err != nil {
		return false, err
	}
	if isTempExecutable(exe) {
		return false, nil
	}
	created, err := ensureDesktopShortcutOS(exe)
	if err != nil {
		return created, err
	}
	if saveVersion != nil {
		if sErr := saveVersion(NormalizeShortcutVersion(currentVersion)); sErr != nil {
			return created, sErr
		}
	}
	return created, nil
}

func resolveCurrentExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("无法获取程序路径：%w", err)
	}
	if resolved, rErr := filepath.EvalSymlinks(exe); rErr == nil && resolved != "" {
		exe = resolved
	}
	if abs, aErr := filepath.Abs(exe); aErr == nil && abs != "" {
		exe = abs
	}
	return exe, nil
}

func isSamePathCI(a, b string) bool {
	ca := filepath.Clean(strings.TrimSpace(a))
	cb := filepath.Clean(strings.TrimSpace(b))
	if ca == "" || cb == "" {
		return false
	}
	if strings.EqualFold(ca, cb) {
		return true
	}
	if ra, err := filepath.EvalSymlinks(ca); err == nil && ra != "" {
		ca = filepath.Clean(ra)
	}
	if rb, err := filepath.EvalSymlinks(cb); err == nil && rb != "" {
		cb = filepath.Clean(rb)
	}
	if strings.EqualFold(ca, cb) {
		return true
	}
	if fa, err1 := os.Stat(ca); err1 == nil {
		if fb, err2 := os.Stat(cb); err2 == nil {
			return os.SameFile(fa, fb)
		}
	}
	return false
}

func renderLinuxDesktopShortcut(exePath string) string {
	quoted := strings.ReplaceAll(strings.TrimSpace(exePath), `"`, `\"`)
	return fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=%s
Comment=%s
Exec="%s"
Terminal=false
Categories=Graphics;Utility;
`, DesktopShortcutName, DesktopShortcutDescription, quoted)
}
