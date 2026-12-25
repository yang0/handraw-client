package desktop

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	_ "golang.org/x/image/webp"

	"github.com/yang0/handraw-client/internal/server"
)

// OpenBrowser opens an http/https URL in the user's default web browser.
func OpenBrowser(rawURL string) error {
	if !strings.HasPrefix(rawURL, "https://") && !strings.HasPrefix(rawURL, "http://") {
		return fmt.Errorf("不支持的链接协议")
	}
	return openBrowserOS(rawURL)
}

// OpenFolder opens a folder (or highlights a file on Windows/macOS) without blocking the UI thread.
func OpenFolder(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command(windowsExplorer())
		prepareWindowsExplorerCmd(cmd, path, st.IsDir())
	case "darwin":
		if st.IsDir() {
			cmd = exec.Command("open", path)
		} else {
			cmd = exec.Command("open", "-R", path)
		}
	default:
		target := path
		if !st.IsDir() {
			target = filepath.Dir(path)
		}
		cmd = exec.Command("xdg-open", target)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// prepareClipboardImagePath ensures the file passed to the OS clipboard helper
// is in a format natively supported by that platform's clipboard API (#414):
//   - Windows GDI+ System.Drawing.Image.FromFile fails with OutOfMemoryException
//     on WebP files, so non-PNG/JPEG/GIF/BMP inputs are transcoded to a temp PNG.
//   - macOS osascript reads bytes as «class PNGf», so non-PNG inputs are
//     transcoded to a temp PNG for reliable pasting into WeChat/Docs/Figma.
func prepareClipboardImagePath(path, targetOS string) (string, func(), error) {
	noop := func() {}
	f, err := os.Open(path)
	if err != nil {
		return "", noop, err
	}
	head := make([]byte, 16)
	n, rErr := f.Read(head)
	_ = f.Close()
	if rErr != nil && n == 0 {
		return "", noop, rErr
	}
	head = head[:n]
	isPNG := len(head) >= 8 && bytes.Equal(head[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	isJPEG := len(head) >= 2 && head[0] == 0xFF && head[1] == 0xD8
	isGIF := len(head) >= 6 && (bytes.HasPrefix(head, []byte("GIF87a")) || bytes.HasPrefix(head, []byte("GIF89a")))
	isBMP := len(head) >= 2 && head[0] == 'B' && head[1] == 'M'

	switch targetOS {
	case "windows":
		if isPNG || isJPEG || isGIF || isBMP {
			return path, noop, nil
		}
	case "darwin":
		if isPNG {
			return path, noop, nil
		}
	default:
		return path, noop, nil
	}

	src, err := os.Open(path)
	if err != nil {
		return "", noop, err
	}
	img, _, err := image.Decode(src)
	_ = src.Close()
	if err != nil {
		return "", noop, fmt.Errorf("解码图片格式失败：%w", err)
	}
	tmp, err := os.CreateTemp("", "handraw-clip-*.png")
	if err != nil {
		return "", noop, err
	}
	tmpPath := tmp.Name()
	if err := png.Encode(tmp, img); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", noop, fmt.Errorf("转码临时 PNG 失败：%w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", noop, err
	}
	return tmpPath, func() { _ = os.Remove(tmpPath) }, nil
}

// CopyImageFile puts an image file onto the OS clipboard so the user can paste into WeChat / Docs.
func CopyImageFile(path string) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	clipPath, cleanup, err := prepareClipboardImagePath(path, runtime.GOOS)
	if err != nil {
		return fmt.Errorf("复制图片失败：%w", err)
	}
	defer cleanup()

	switch runtime.GOOS {
	case "windows":
		cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-STA", "-Command",
			`[Console]::OutputEncoding=[System.Text.Encoding]::UTF8; $OutputEncoding=[System.Text.Encoding]::UTF8; Add-Type -AssemblyName System.Windows.Forms; Add-Type -AssemblyName System.Drawing; $img=[System.Drawing.Image]::FromFile($env:HANDRAW_CLIP_PATH); try { [System.Windows.Forms.Clipboard]::SetImage($img) } finally { $img.Dispose() }`)
		hideDesktopSubprocessWindow(cmd)
		cmd.Env = append(os.Environ(), "HANDRAW_CLIP_PATH="+clipPath)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("复制图片失败：%w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	case "darwin":
		cmd := exec.Command("osascript", "-e", `on run argv`, "-e", `set the clipboard to (read (POSIX file (item 1 of argv)) as «class PNGf»)`, "-e", `end run`, clipPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("复制图片失败：%w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	default:
		return fmt.Errorf("当前系统不支持命令行复制图片")
	}
}

// CopyFileOS puts any local file (e.g. MP4 video or original image) onto the OS
// clipboard as a file drop entry so the user can Ctrl+V / Cmd+V directly into WeChat.
func CopyFileOS(path string) error {
	abs, err := filepath.Abs(strings.TrimSpace(path))
	if err != nil {
		return err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if st.IsDir() {
		return fmt.Errorf("不能将文件夹作为单个文件复制")
	}
	switch runtime.GOOS {
	case "windows":
		cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-STA", "-Command",
			`[Console]::OutputEncoding=[System.Text.Encoding]::UTF8; $OutputEncoding=[System.Text.Encoding]::UTF8; Add-Type -AssemblyName System.Windows.Forms; $col = New-Object System.Collections.Specialized.StringCollection; [void]$col.Add($env:HANDRAW_CLIP_FILE); [System.Windows.Forms.Clipboard]::SetFileDropList($col)`)
		hideDesktopSubprocessWindow(cmd)
		cmd.Env = append(os.Environ(), "HANDRAW_CLIP_FILE="+abs)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("复制文件失败：%w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	case "darwin":
		cmd := exec.Command("osascript", "-e", `on run argv`, "-e", `set the clipboard to POSIX file (item 1 of argv)`, "-e", `end run`, abs)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("复制文件失败：%w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	default:
		return fmt.Errorf("当前系统不支持命令行复制文件")
	}
}

// CopyTextOS writes plain UTF-8 text to the OS clipboard.
func CopyTextOS(text string) error {
	switch runtime.GOOS {
	case "windows":
		cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-STA", "-Command",
			`Add-Type -AssemblyName System.Windows.Forms; [System.Windows.Forms.Clipboard]::SetText($env:HANDRAW_CLIP_TEXT)`)
		hideDesktopSubprocessWindow(cmd)
		cmd.Env = append(os.Environ(), "HANDRAW_CLIP_TEXT="+text)
		return cmd.Run()
	case "darwin":
		cmd := exec.Command("pbcopy")
		cmd.Stdin = strings.NewReader(text)
		return cmd.Run()
	default:
		cmd := exec.Command("xclip", "-selection", "clipboard")
		cmd.Stdin = strings.NewReader(text)
		return cmd.Run()
	}
}

// PickDirectoryOS opens a native OS folder selection dialog and returns the
// chosen directory path (or empty string if canceled).
func PickDirectoryOS() (string, error) {
	switch runtime.GOOS {
	case "windows":
		cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-STA", "-Command",
			`[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false); Add-Type -AssemblyName System.Windows.Forms; $d = New-Object System.Windows.Forms.FolderBrowserDialog; $d.Description = '选择文件夹'; if ($d.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) { Write-Output $d.SelectedPath }`)
		hideDesktopSubprocessWindow(cmd)
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("打开目录选择器失败：%w", err)
		}
		return strings.TrimSpace(string(out)), nil
	case "darwin":
		cmd := exec.Command("osascript", "-e", `POSIX path of (choose folder with prompt "选择文件夹")`)
		out, err := cmd.Output()
		if err != nil {
			return "", nil
		}
		return strings.TrimRight(strings.TrimSpace(string(out)), "/"), nil
	default:
		return "", fmt.Errorf("当前系统不支持原生目录选择器")
	}
}

// SaveFileOS opens a native OS Save File dialog for web-mode fallback and
// returns the chosen destination path (or empty string if canceled) (#873).
func SaveFileOS(defaultName, dir string) (string, error) {
	name := strings.TrimSpace(defaultName)
	initDir := strings.TrimSpace(dir)
	switch runtime.GOOS {
	case "windows":
		escPS := func(v string) string { return strings.ReplaceAll(v, "'", "''") }
		script := fmt.Sprintf(
			`[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false); Add-Type -AssemblyName System.Windows.Forms; $d = New-Object System.Windows.Forms.SaveFileDialog; $d.Title = '保存图片'; $d.Filter = '图片文件 (*.png;*.jpg;*.jpeg;*.webp;*.gif)|*.png;*.jpg;*.jpeg;*.webp;*.gif|所有文件 (*.*)|*.*'; $d.FileName = '%s'; if ('%s' -ne '' -and (Test-Path -LiteralPath '%s')) { $d.InitialDirectory = '%s' }; if ($d.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) { Write-Output $d.FileName }`,
			escPS(name), escPS(initDir), escPS(initDir), escPS(initDir),
		)
		cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-STA", "-Command", script)
		hideDesktopSubprocessWindow(cmd)
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("打开保存对话框失败：%w", err)
		}
		return strings.TrimSpace(string(out)), nil
	case "darwin":
		escAS := func(v string) string {
			v = strings.ReplaceAll(v, `\`, `\\`)
			return strings.ReplaceAll(v, `"`, `\"`)
		}
		script := `POSIX path of (choose file name with prompt "保存图片"`
		if name != "" {
			script += fmt.Sprintf(` default name "%s"`, escAS(name))
		}
		if initDir != "" {
			script += fmt.Sprintf(` default location (POSIX file "%s")`, escAS(initDir))
		}
		script += `)`
		cmd := exec.Command("osascript", "-e", script)
		out, err := cmd.Output()
		if err != nil {
			return "", nil
		}
		return strings.TrimSpace(string(out)), nil
	default:
		return "", fmt.Errorf("当前系统不支持原生保存对话框")
	}
}

// NotifyOS sends a non-intrusive native OS tray/desktop notification without
// blocking the caller (#950). Title and message are passed via environment
// variables (Windows) or argv (macOS) so untrusted characters can never inject
// script syntax.
func NotifyOS(title, message string) error {
	title = strings.TrimSpace(title)
	message = strings.TrimSpace(message)
	if title == "" && message == "" {
		return nil
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		script := `[Console]::OutputEncoding=[System.Text.Encoding]::UTF8; Add-Type -AssemblyName System.Windows.Forms; Add-Type -AssemblyName System.Drawing; $n = New-Object System.Windows.Forms.NotifyIcon; try { $n.Icon = [System.Drawing.SystemIcons]::Information; $n.BalloonTipIcon = [System.Windows.Forms.ToolTipIcon]::Info; $n.BalloonTipTitle = $env:HANDRAW_NOTIFY_TITLE; $n.BalloonTipText = $env:HANDRAW_NOTIFY_BODY; $n.Visible = $true; $n.ShowBalloonTip(6000); Start-Sleep -Milliseconds 6500 } finally { $n.Visible = $false; $n.Dispose() }`
		cmd = exec.Command("powershell", "-NoProfile", "-NonInteractive", "-STA", "-Command", script)
		hideDesktopSubprocessWindow(cmd)
		cmd.Env = append(os.Environ(),
			"HANDRAW_NOTIFY_TITLE="+title,
			"HANDRAW_NOTIFY_BODY="+message,
		)
	case "darwin":
		cmd = exec.Command("osascript",
			"-e", `on run argv`,
			"-e", `display notification (item 2 of argv) with title (item 1 of argv)`,
			"-e", `end run`,
			title, message,
		)
	default:
		bin, err := exec.LookPath("notify-send")
		if err != nil {
			return nil
		}
		cmd = exec.Command(bin, title, message)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

type webHost struct{}

// WebHost returns a server.Host backed by OS tools for `handraw web` debug mode.
func WebHost() server.Host { return webHost{} }

func (webHost) OpenURL(url string) error     { return OpenBrowser(url) }
func (webHost) OpenPath(path string) error              { return OpenFolder(path) }
func (webHost) CopyImage(path string) error             { return CopyImageFile(path) }
func (webHost) CopyFile(path string) error              { return CopyFileOS(path) }
func (webHost) CopyText(text string) error              { return CopyTextOS(text) }
func (webHost) StartFileDrag(path string) (bool, error) { return StartFileDragOS(path) }
func (webHost) PickDirectory() (string, error) { return PickDirectoryOS() }
func (webHost) SaveFile(defaultName, dir string) (string, error) {
	return SaveFileOS(defaultName, dir)
}
func (webHost) ShowMain()                    {}
func (webHost) HideQuick()                   {}
func (webHost) Restart()                     {}
func (webHost) Quit()                        {}
func (webHost) SetHotkey(string) error       { return nil }
func (webHost) SetAutoStart(enabled bool) error { return SetAutoStart(enabled) }
