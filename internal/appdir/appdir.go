// Package appdir resolves the per-user directories the client writes to.
package appdir

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
)

const (
	AppName         = "handraw-client"
	pointerFileName = "data-dir.txt"
)

type driveInfo struct {
	Root       string
	FreeBytes  uint64
	TotalBytes uint64
}

var (
	mu            sync.Mutex
	customRoot    string
	defaultCached string
	testFallback  string
)

// Root is the data directory:
//   - On Windows: scans all local fixed drives and selects the writable drive
//     with the largest available free space (<Drive>:\handraw-client), pinning
//     the choice in %APPDATA%\handraw-client\data-dir.txt so later launches do
//     not drift when disk usage changes (#125).
//   - On macOS: ~/Library/Application Support/handraw-client.
//   - Elsewhere: $XDG_DATA_HOME/handraw-client or ~/.local/share/handraw-client.
//
// SetRoot (explicit test override) and HANDRAW_HOME always take precedence.
// Under `go test` (`testing.Testing()`), Root never falls through to the real
// per-user directory so un-isolated tests cannot pollute user data (#313).
func Root() string {
	mu.Lock()
	defer mu.Unlock()

	if customRoot != "" {
		_ = os.MkdirAll(customRoot, 0o755)
		return customRoot
	}
	if v := strings.TrimSpace(os.Getenv("HANDRAW_HOME")); v != "" {
		_ = os.MkdirAll(v, 0o755)
		return v
	}
	if testing.Testing() {
		if testFallback == "" {
			dir, err := os.MkdirTemp("", "handraw-test-home-*")
			if err != nil {
				dir = filepath.Join(os.TempDir(), "handraw-test-home")
			}
			testFallback = dir
		}
		_ = os.MkdirAll(testFallback, 0o755)
		return testFallback
	}
	if defaultCached == "" {
		defaultCached = defaultRoot()
	}
	_ = os.MkdirAll(defaultCached, 0o755)
	return defaultCached
}

// SetRoot overrides the root (tests only). Passing "" clears the explicit override.
func SetRoot(dir string) {
	mu.Lock()
	defer mu.Unlock()
	customRoot = strings.TrimSpace(dir)
	if customRoot != "" {
		_ = os.MkdirAll(customRoot, 0o755)
	}
}

func windowsAppDataDir() string {
	if v := strings.TrimSpace(os.Getenv("APPDATA")); v != "" {
		return filepath.Join(v, AppName)
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, "AppData", "Roaming", AppName)
	}
	return ""
}

// FallbackWritableRoot returns a per-user writable data directory suitable when
// the primary/pinned Windows drive root is not writable (#499).
func FallbackWritableRoot() string {
	candidates := []string{
		windowsAppDataDir(),
	}
	if v := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); v != "" {
		candidates = append(candidates, filepath.Join(v, AppName))
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".local", "share", AppName))
	}
	for _, c := range candidates {
		if c != "" && ProbeDirWritable(c) {
			return c
		}
	}
	return windowsAppDataDir()
}

func defaultRoot() string {
	switch runtime.GOOS {
	case "windows":
		appdataBase := windowsAppDataDir()
		return selectWindowsRoot(windowsRootConfig{
			appdataDir:    appdataBase,
			systemDrive:   systemDriveRoot(),
			drives:        listFixedDrives(),
			hasData:       hasExistingData,
			probeWritable: probeDirWritable,
			readPointer:   readPointerFile,
			writePointer:  writePointerFile,
			migrateSeed:   MigrateSeedFiles,
		})
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, "Library", "Application Support", AppName)
		}
	}
	if v := os.Getenv("XDG_DATA_HOME"); v != "" {
		return filepath.Join(v, AppName)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", AppName)
}

type windowsRootConfig struct {
	appdataDir    string
	systemDrive   string
	drives        []driveInfo
	hasData       func(dir string) bool
	probeWritable func(dir string) bool
	readPointer   func(path string) string
	writePointer  func(path, dir string)
	migrateSeed   func(srcDir, dstDir string)
}

func normalizeDriveRoot(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && s[1] == ':' {
		return strings.ToUpper(s[:2]) + `\`
	}
	return strings.ToUpper(s)
}

func isSameDrive(path, driveRoot string) bool {
	if driveRoot == "" || len(path) < 2 || path[1] != ':' {
		return false
	}
	return strings.EqualFold(normalizeDriveRoot(path[:2]), normalizeDriveRoot(driveRoot))
}

func hasExistingData(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	for _, name := range []string{"db.sqlite", "settings.json"} {
		if st, err := os.Stat(filepath.Join(dir, name)); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

// ProbeDirWritable verifies dir can be created and a temp file can be created
// and deleted inside it. It also returns false if creating fails (e.g. Access is denied).
func ProbeDirWritable(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false
	}
	f, err := os.CreateTemp(dir, ".handraw-probe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

func probeFileWritableIfExists(path string) bool {
	st, err := os.Stat(path)
	if err != nil {
		return os.IsNotExist(err)
	}
	if st.IsDir() {
		return false
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		// Clear DOS read-only bit if the account owns the file; real ACL denials still fail.
		_ = os.Chmod(path, 0o644)
		f, err = os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			return false
		}
	}
	_ = f.Close()
	return true
}

func probeDirWritable(dir string) bool {
	if !ProbeDirWritable(dir) {
		return false
	}
	for _, name := range []string{"db.sqlite", "db.sqlite-wal", "db.sqlite-shm", "settings.json"} {
		if !probeFileWritableIfExists(filepath.Join(dir, name)) {
			return false
		}
	}
	return true
}

// MigrateSeedFiles copies readable core state files (SQLite DB and settings.json)
// from an unwritable legacy directory into a writable fallback directory without
// overwriting files that already exist in dstDir (#499).
func MigrateSeedFiles(srcDir, dstDir string) {
	srcClean := filepath.Clean(strings.TrimSpace(srcDir))
	dstClean := filepath.Clean(strings.TrimSpace(dstDir))
	if srcClean == "" || dstClean == "" || strings.EqualFold(srcClean, dstClean) {
		return
	}
	if err := os.MkdirAll(dstClean, 0o755); err != nil {
		return
	}
	for _, name := range []string{"db.sqlite", "db.sqlite-wal", "db.sqlite-shm", "settings.json"} {
		dstPath := filepath.Join(dstClean, name)
		if _, err := os.Stat(dstPath); err == nil {
			continue
		}
		srcPath := filepath.Join(srcClean, name)
		in, err := os.Open(srcPath)
		if err != nil {
			continue
		}
		out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
		if err != nil {
			_ = in.Close()
			continue
		}
		_, copyErr := io.Copy(out, in)
		_ = in.Close()
		_ = out.Close()
		if copyErr != nil {
			_ = os.Remove(dstPath)
		}
	}
}

// PinPointer updates %APPDATA%\handraw-client\data-dir.txt to point to dir.
func PinPointer(dir string) {
	if runtime.GOOS != "windows" {
		return
	}
	if appdata := windowsAppDataDir(); appdata != "" {
		writePointerFile(filepath.Join(appdata, pointerFileName), dir)
	}
}

func readPointerFile(path string) string {
	if path == "" {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func writePointerFile(path, dir string) {
	if path == "" || dir == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, []byte(dir+"\n"), 0o644)
}

func selectWindowsRoot(cfg windowsRootConfig) string {
	sysDrive := normalizeDriveRoot(cfg.systemDrive)
	if sysDrive == "" {
		sysDrive = `C:\`
	}
	pointerPath := ""
	if cfg.appdataDir != "" {
		pointerPath = filepath.Join(cfg.appdataDir, pointerFileName)
	}

	isWritable := func(dir string) bool {
		return cfg.probeWritable == nil || cfg.probeWritable(dir)
	}
	unwritableSeed := ""

	// 1. Honor pinned data-dir.txt only while the pinned directory (and its DB/settings)
	// remain genuinely writable; never stick to an ACL-locked directory (#125, #499).
	if pointerPath != "" && cfg.readPointer != nil {
		if pinned := strings.TrimSpace(cfg.readPointer(pointerPath)); pinned != "" {
			if isWritable(pinned) {
				return pinned
			}
			if cfg.hasData != nil && cfg.hasData(pinned) {
				unwritableSeed = pinned
			}
		}
	}

	// Sort drives by available free space descending; tie-break prefers non-system drives, then drive letter.
	sorted := make([]driveInfo, len(cfg.drives))
	copy(sorted, cfg.drives)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].FreeBytes != sorted[j].FreeBytes {
			return sorted[i].FreeBytes > sorted[j].FreeBytes
		}
		iSys := isSameDrive(sorted[i].Root, sysDrive)
		jSys := isSameDrive(sorted[j].Root, sysDrive)
		if iSys != jSys {
			return !iSys
		}
		return strings.ToUpper(sorted[i].Root) < strings.ToUpper(sorted[j].Root)
	})

	finishChoice := func(chosen string, pin bool) string {
		if unwritableSeed != "" && !strings.EqualFold(filepath.Clean(unwritableSeed), filepath.Clean(chosen)) && cfg.migrateSeed != nil {
			cfg.migrateSeed(unwritableSeed, chosen)
		}
		if pin && pointerPath != "" && cfg.writePointer != nil && !strings.EqualFold(filepath.Clean(chosen), filepath.Clean(cfg.appdataDir)) {
			cfg.writePointer(pointerPath, chosen)
		} else if !pin && unwritableSeed != "" && pointerPath != "" && cfg.writePointer != nil {
			cfg.writePointer(pointerPath, chosen)
		}
		return chosen
	}

	// 3. Recover existing writable <Drive>:\handraw-client data if pointer file was cleared/reinstalled.
	if cfg.hasData != nil {
		for _, d := range sorted {
			if isSameDrive(d.Root, sysDrive) {
				continue
			}
			cand := filepath.Join(normalizeDriveRoot(d.Root), AppName)
			if cfg.hasData(cand) {
				if isWritable(cand) {
					return finishChoice(cand, true)
				}
				if unwritableSeed == "" {
					unwritableSeed = cand
				}
			}
		}
	}

	// 4. Fresh install (or fallback from unwritable seed): pick the writable fixed drive with the largest free space.
	for _, d := range sorted {
		rootNorm := normalizeDriveRoot(d.Root)
		if rootNorm == "" {
			continue
		}
		cand := filepath.Join(rootNorm, AppName)
		if isSameDrive(rootNorm, sysDrive) && cfg.appdataDir != "" {
			// Avoid UAC issues on C:\ root if system drive wins (e.g., single-disk laptop).
			cand = cfg.appdataDir
		}
		if isWritable(cand) {
			return finishChoice(cand, !strings.EqualFold(filepath.Clean(cand), filepath.Clean(cfg.appdataDir)))
		}
	}

	// 5. Fallback to %APPDATA%\handraw-client or user home.
	if cfg.appdataDir != "" {
		return finishChoice(cfg.appdataDir, false)
	}
	home, _ := os.UserHomeDir()
	return finishChoice(filepath.Join(home, ".local", "share", AppName), false)
}

func sub(name string) string {
	p := filepath.Join(Root(), name)
	_ = os.MkdirAll(p, 0o755)
	return p
}

func Resources() string       { return sub("resources") }
func Galleries() string       { return sub("galleries") }
func PromptPacks() string     { return sub("prompt-packs") }
func Library() string         { return sub("library") }
func Cache() string           { return sub("cache") }
func Plugins() string         { return sub("plugins") }
func Skills() string          { return sub("skills") }
func Logs() string            { return sub("logs") }
func Updates() string         { return sub("updates") }
func DBPath() string          { return filepath.Join(Root(), "db.sqlite") }
func Settings() string        { return filepath.Join(Root(), "settings.json") }

// WorksFallbackCandidates returns ordered writable fallback locations for generated works
// when the configured WorksDir loses write permissions on Windows (#499).
func WorksFallbackCandidates() []string {
	var cands []string
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		cands = append(cands, filepath.Join(home, "Pictures", "手绘风作品"))
		cands = append(cands, filepath.Join(home, "Documents", "手绘风作品"))
	}
	cands = append(cands, filepath.Join(Root(), "works"))
	if fb := FallbackWritableRoot(); fb != "" {
		cands = append(cands, filepath.Join(fb, "works"))
	}
	return cands
}

// DefaultWorks is the default folder for generated images. Users can move it.
// On Windows, when Root() resides on a non-system drive (e.g. G:\handraw-client),
// generated works default to <Root>\works so bulk images also stay off C:.
func DefaultWorks() string {
	if testing.Testing() {
		return filepath.Join(Root(), "works")
	}
	cand := defaultWorksFor(runtime.GOOS, Root(), systemDriveRoot())
	if ProbeDirWritable(cand) {
		return cand
	}
	for _, fb := range WorksFallbackCandidates() {
		if fb != "" && ProbeDirWritable(fb) {
			return fb
		}
	}
	return cand
}

func defaultWorksFor(goos, rootDir, sysDrive string) string {
	if goos == "windows" && rootDir != "" && sysDrive != "" && !isSameDrive(rootDir, sysDrive) {
		return filepath.Join(rootDir, "works")
	}
	if home, err := os.UserHomeDir(); err == nil {
		pics := filepath.Join(home, "Pictures")
		if st, err := os.Stat(pics); err == nil && st.IsDir() {
			return filepath.Join(pics, "手绘风作品")
		}
	}
	return filepath.Join(rootDir, "works")
}
