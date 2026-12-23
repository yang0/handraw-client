package server

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

var ffmpegInstallOnce sync.Once
var ffmpegInstallErr error

const ffmpegOfficialDownloadURL = "https://ffmpeg.org/download.html"

// ensureFFmpeg makes a missing video component available using the platform's
// trusted package manager. It is called only when the user starts media work.
func ensureFFmpeg(ctx context.Context) error {
	if _, err := resolveExternalMediaTool("ffmpeg"); err == nil {
		return nil
	}
	ffmpegInstallOnce.Do(func() {
		installCtx, cancel := context.WithTimeout(ctx, 8*time.Minute)
		defer cancel()
		var cmd *exec.Cmd
		switch runtime.GOOS {
		case "windows":
			cmd = exec.CommandContext(installCtx, "winget", "install", "--id", "Gyan.FFmpeg.Shared", "--exact", "--silent", "--accept-package-agreements", "--accept-source-agreements")
		case "darwin":
			cmd = exec.CommandContext(installCtx, "brew", "install", "ffmpeg")
		default:
			ffmpegInstallErr = fmt.Errorf("当前系统暂不支持自动安装 FFmpeg，请打开官方页面下载安装：%s", ffmpegOfficialDownloadURL)
			return
		}
		output, err := cmd.CombinedOutput()
		if err != nil {
			detail := strings.TrimSpace(string(output))
			if detail == "" {
				detail = err.Error()
			}
			ffmpegInstallErr = fmt.Errorf("自动安装 FFmpeg 失败，请从官方页面下载安装后重启客户端：%s（安装器信息：%s）", ffmpegOfficialDownloadURL, detail)
			return
		}
		if _, err := resolveExternalMediaTool("ffmpeg"); err != nil {
			ffmpegInstallErr = fmt.Errorf("FFmpeg 安装完成但未找到可执行文件，请重启客户端；仍失败时请从官方页面下载安装：%s", ffmpegOfficialDownloadURL)
		}
	})
	if ffmpegInstallErr != nil {
		return ffmpegInstallErr
	}
	if _, err := resolveExternalMediaTool("ffmpeg"); err != nil {
		return fmt.Errorf("未检测到 FFmpeg，请从官方页面下载安装后重启客户端：%s", ffmpegOfficialDownloadURL)
	}
	return nil
}
