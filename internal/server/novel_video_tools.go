package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const ffmpegOfficialDownloadURL = "https://ffmpeg.org/download.html"

var errFFmpegAutoInstallUnsupported = errors.New("ffmpeg auto-install unsupported on this OS")

var (
	ffmpegMu         sync.Mutex
	ffmpegCachedPath string
	resolveFFmpegFn  = resolveExternalMediaTool
	runFFmpegInstall = defaultRunFFmpegInstall
)

func resolveDarwinBrewBinary(darwinDirs []string, lookPath func(string) (string, error)) string {
	if p, err := lookPath("brew"); err == nil && p != "" {
		return p
	}
	for _, dir := range darwinDirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		cand := filepath.Join(dir, "brew")
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	return "brew"
}

func resolveWindowsWinGetBinary(localAppData string, lookPath func(string) (string, error)) string {
	if p, err := lookPath("winget"); err == nil && p != "" {
		return p
	}
	if strings.TrimSpace(localAppData) != "" {
		cand := filepath.Join(localAppData, "Microsoft", "WindowsApps", "winget.exe")
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	return "winget"
}

func defaultRunFFmpegInstall(ctx context.Context) ([]byte, error) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
		if localAppData == "" {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				localAppData = filepath.Join(home, "AppData", "Local")
			}
		}
		wingetBin := resolveWindowsWinGetBinary(localAppData, exec.LookPath)
		cmd = exec.CommandContext(ctx, wingetBin, "install", "--id", "Gyan.FFmpeg.Shared", "--exact", "--silent", "--accept-package-agreements", "--accept-source-agreements")
		hideSubprocessWindow(cmd)
	case "darwin":
		brewBin := resolveDarwinBrewBinary(defaultDarwinMediaToolDirs, exec.LookPath)
		cmd = exec.CommandContext(ctx, brewBin, "install", "ffmpeg")
		pathEnv := os.Getenv("PATH")
		extra := strings.Join(defaultDarwinMediaToolDirs, string(os.PathListSeparator))
		if pathEnv != "" {
			extra = extra + string(os.PathListSeparator) + pathEnv
		}
		cmd.Env = append(os.Environ(), "PATH="+extra)
	default:
		return nil, errFFmpegAutoInstallUnsupported
	}
	return cmd.CombinedOutput()
}

// ensureFFmpeg makes a missing video component available using the platform's
// trusted package manager. It caches ONLY a verified executable path and retries
// cleanly on subsequent calls if a previous lookup or installation failed (#985).
func ensureFFmpeg(ctx context.Context) error {
	ffmpegMu.Lock()
	defer ffmpegMu.Unlock()

	if ffmpegCachedPath != "" {
		if st, err := os.Stat(ffmpegCachedPath); err == nil && !st.IsDir() {
			return nil
		}
		ffmpegCachedPath = ""
	}
	if p, err := resolveFFmpegFn("ffmpeg"); err == nil && p != "" {
		ffmpegCachedPath = p
		return nil
	}

	installCtx, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()

	output, err := runFFmpegInstall(installCtx)
	if err != nil {
		if errors.Is(err, errFFmpegAutoInstallUnsupported) {
			return fmt.Errorf("当前系统暂不支持自动安装 FFmpeg，请打开官方页面下载安装：%s", ffmpegOfficialDownloadURL)
		}
		detail := strings.TrimSpace(string(output))
		if detail == "" {
			detail = err.Error()
		}
		return fmt.Errorf("自动安装 FFmpeg 失败，请从官方页面下载安装后重启客户端：%s（安装器信息：%s）", ffmpegOfficialDownloadURL, detail)
	}

	p, err := resolveFFmpegFn("ffmpeg")
	if err != nil || p == "" {
		return fmt.Errorf("FFmpeg 安装完成但未找到可执行文件，请重启客户端；仍失败时请从官方页面下载安装：%s", ffmpegOfficialDownloadURL)
	}
	ffmpegCachedPath = p
	return nil
}
