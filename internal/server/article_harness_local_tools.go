package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/harnesses"
	"github.com/yang0/handraw-client/internal/mcpclient"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/settings"
)

const (
	maxLocalListEntries   = 150
	maxLocalReadFileBytes = 2 << 20 // 2 MiB
	maxLocalReadRunes     = 12000
	maxLocalSearchHits    = 40
	maxLocalCmdOutBytes   = 16 << 10 // 16 KiB per stream
)

func resolveVaultSubPath(vaultDir, rawPath string) (string, string, error) {
	base := strings.TrimSpace(vaultDir)
	if base == "" {
		return "", "", bad("当前未配置文章库目录，无法访问本地工作区文件")
	}
	absBase, err := filepath.Abs(base)
	if err != nil {
		return "", "", err
	}
	cleanRaw := strings.TrimSpace(strings.ReplaceAll(rawPath, "\\", "/"))
	cleanRaw = strings.TrimPrefix(cleanRaw, "./")
	var target string
	if cleanRaw == "" || cleanRaw == "." {
		target = absBase
	} else if filepath.IsAbs(rawPath) {
		target = filepath.Clean(rawPath)
	} else {
		target = filepath.Join(absBase, filepath.FromSlash(cleanRaw))
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", "", err
	}
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil {
		return "", "", bad("路径非法")
	}
	relSlash := filepath.ToSlash(rel)
	if relSlash == ".." || strings.HasPrefix(relSlash, "../") {
		return "", "", bad("安全限制：仅允许访问当前文章库目录内的文件")
	}
	return absTarget, relSlash, nil
}

func isSkippedLocalDir(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case ".git", "node_modules", ".obsidian", ".trash", "__pycache__":
		return true
	}
	return false
}

func looksBinaryExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp", ".ico", ".mp4", ".mov", ".mp3", ".wav", ".pdf", ".zip", ".7z", ".tar", ".gz", ".exe", ".dll", ".so", ".dylib", ".db", ".sqlite", ".woff", ".woff2", ".ttf":
		return true
	}
	return false
}

func (s *Server) localToolListFiles(vaultDir, rawPath string, maxDepth int) (string, int, error) {
	absRoot, relRoot, err := resolveVaultSubPath(vaultDir, rawPath)
	if err != nil {
		return "", 0, err
	}
	info, err := os.Stat(absRoot)
	if err != nil {
		return "", 0, fmt.Errorf("目录不存在：%s", relRoot)
	}
	if !info.IsDir() {
		return fmt.Sprintf("- %s (%d bytes)", relRoot, info.Size()), 1, nil
	}
	if maxDepth <= 0 {
		maxDepth = 2
	}
	if maxDepth > 5 {
		maxDepth = 5
	}
	var lines []string
	truncated := false
	_ = filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return nil
		}
		if p == absRoot {
			return nil
		}
		rel, rErr := filepath.Rel(absRoot, p)
		if rErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		depth := strings.Count(relSlash, "/") + 1
		if d.IsDir() {
			if isSkippedLocalDir(d.Name()) {
				return filepath.SkipDir
			}
			if depth > maxDepth {
				return filepath.SkipDir
			}
		} else if depth > maxDepth {
			return nil
		}
		if len(lines) >= maxLocalListEntries {
			truncated = true
			return fs.SkipAll
		}
		displayRel := relSlash
		if relRoot != "." {
			displayRel = relRoot + "/" + relSlash
		}
		if d.IsDir() {
			lines = append(lines, fmt.Sprintf("- [dir] %s/", displayRel))
		} else {
			sz := int64(0)
			if fi, err := d.Info(); err == nil {
				sz = fi.Size()
			}
			lines = append(lines, fmt.Sprintf("- %s (%d bytes)", displayRel, sz))
		}
		return nil
	})
	sort.Strings(lines)
	if len(lines) == 0 {
		return "（目录为空）", 0, nil
	}
	out := strings.Join(lines, "\n")
	if truncated {
		out += fmt.Sprintf("\n…（已截断，仅显示前 %d 项）", maxLocalListEntries)
	}
	return out, len(lines), nil
}

func (s *Server) localToolReadFile(vaultDir, rawPath string, startLine, endLine int) (string, int, error) {
	if strings.TrimSpace(rawPath) == "" {
		return "", 0, bad("read_file 需要提供 path 参数")
	}
	absPath, relSlash, err := resolveVaultSubPath(vaultDir, rawPath)
	if err != nil {
		return "", 0, err
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return "", 0, fmt.Errorf("文件不存在：%s", relSlash)
	}
	if info.IsDir() {
		return "", 0, fmt.Errorf("%s 是目录，请改用 list_files", relSlash)
	}
	if info.Size() > maxLocalReadFileBytes {
		return "", 0, fmt.Errorf("文件过大（%d 字节），超过单次读取上限", info.Size())
	}
	b, err := os.ReadFile(absPath)
	if err != nil {
		return "", 0, err
	}
	if bytes.IndexByte(b, 0) >= 0 {
		return "", 0, fmt.Errorf("%s 为二进制文件，无法作为文本读取", relSlash)
	}
	text := strings.ReplaceAll(string(b), "\r\n", "\n")
	allLines := strings.Split(text, "\n")
	total := len(allLines)
	if startLine <= 0 {
		startLine = 1
	}
	if startLine > total {
		return fmt.Sprintf("（文件共 %d 行，startLine=%d 超出范围）", total, startLine), 0, nil
	}
	if endLine <= 0 || endLine > total {
		endLine = total
	}
	if endLine < startLine {
		endLine = startLine
	}
	if endLine-startLine+1 > 300 {
		endLine = startLine + 299
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("文件：%s（第 %d-%d 行 / 共 %d 行）\n", relSlash, startLine, endLine, total))
	for i := startLine; i <= endLine; i++ {
		sb.WriteString(fmt.Sprintf("%d: %s\n", i, allLines[i-1]))
		if len([]rune(sb.String())) > maxLocalReadRunes {
			sb.WriteString("…（输出已截断，可用 startLine/endLine 分段读取）\n")
			break
		}
	}
	return strings.TrimRight(sb.String(), "\n"), endLine - startLine + 1, nil
}

func (s *Server) localToolSearchFiles(vaultDir, query, rawPath string) (string, int, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return "", 0, bad("search_files 需要提供 query 参数")
	}
	absRoot, relRoot, err := resolveVaultSubPath(vaultDir, rawPath)
	if err != nil {
		return "", 0, err
	}
	lowQ := strings.ToLower(q)
	var hits []string
	_ = filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return nil
		}
		if d.IsDir() {
			if p != absRoot && isSkippedLocalDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if looksBinaryExt(d.Name()) {
			return nil
		}
		fi, err := d.Info()
		if err != nil || fi.Size() > 512<<10 {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil || bytes.IndexByte(b, 0) >= 0 {
			return nil
		}
		rel, err := filepath.Rel(absRoot, p)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if relRoot != "." {
			relSlash = relRoot + "/" + relSlash
		}
		lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
		for idx, ln := range lines {
			if strings.Contains(strings.ToLower(ln), lowQ) {
				trimmed := strings.TrimSpace(ln)
				if len([]rune(trimmed)) > 160 {
					trimmed = string([]rune(trimmed)[:160]) + "…"
				}
				hits = append(hits, fmt.Sprintf("%s:%d: %s", relSlash, idx+1, trimmed))
				if len(hits) >= maxLocalSearchHits {
					return fs.SkipAll
				}
			}
		}
		return nil
	})
	if len(hits) == 0 {
		return fmt.Sprintf("未在 %s 中找到包含 %q 的文本行", relRoot, q), 0, nil
	}
	return strings.Join(hits, "\n"), len(hits), nil
}

func (s *Server) localToolWriteFile(vaultDir, rawPath, content string, appendMode bool) (string, int, error) {
	if strings.TrimSpace(rawPath) == "" {
		return "", 0, bad("write_file 需要提供 path 参数")
	}
	absPath, relSlash, err := resolveVaultSubPath(vaultDir, rawPath)
	if err != nil {
		return "", 0, err
	}
	if relSlash == "." || strings.HasPrefix(relSlash, ".git/") || relSlash == ".git" {
		return "", 0, bad("安全限制：禁止写入该路径")
	}
	if len(content) > maxLocalReadFileBytes {
		return "", 0, bad("写入内容过大，超过单次写入上限")
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return "", 0, err
	}
	if appendMode {
		f, err := os.OpenFile(absPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return "", 0, err
		}
		n, wErr := f.WriteString(content)
		cErr := f.Close()
		if wErr != nil {
			return "", 0, wErr
		}
		if cErr != nil {
			return "", 0, cErr
		}
		return relSlash, n, nil
	}
	if err := os.WriteFile(absPath, []byte(content), 0o644); err != nil {
		return "", 0, err
	}
	return relSlash, len(content), nil
}

func (s *Server) localToolEditFile(vaultDir, rawPath, oldText, newText string, replaceAll bool) (string, int, error) {
	if strings.TrimSpace(rawPath) == "" {
		return "", 0, bad("edit_file 需要提供 path 参数")
	}
	if oldText == "" {
		return "", 0, bad("edit_file 需要提供非空的 oldText 参数")
	}
	absPath, relSlash, err := resolveVaultSubPath(vaultDir, rawPath)
	if err != nil {
		return "", 0, err
	}
	if relSlash == "." || strings.HasPrefix(relSlash, ".git/") || relSlash == ".git" {
		return "", 0, bad("安全限制：禁止修改该路径")
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return "", 0, fmt.Errorf("文件不存在：%s", relSlash)
	}
	if info.IsDir() || info.Size() > maxLocalReadFileBytes {
		return "", 0, bad("目标不是可编辑的文本文件或体积过大")
	}
	b, err := os.ReadFile(absPath)
	if err != nil {
		return "", 0, err
	}
	if bytes.IndexByte(b, 0) >= 0 {
		return "", 0, bad("二进制文件不支持 edit_file")
	}
	rawStr := string(b)
	useCRLF := strings.Contains(rawStr, "\r\n")
	normContent := strings.ReplaceAll(rawStr, "\r\n", "\n")
	normOld := strings.ReplaceAll(oldText, "\r\n", "\n")
	normNew := strings.ReplaceAll(newText, "\r\n", "\n")

	cnt := strings.Count(normContent, normOld)
	if cnt == 0 {
		return "", 0, fmt.Errorf("在 %s 中未找到精确匹配的 oldText，请先用 read_file 核对原文", relSlash)
	}
	if cnt > 1 && !replaceAll {
		return "", 0, fmt.Errorf("在 %s 中找到 %d 处匹配；请补充更多上下文使 oldText 唯一，或设置 replaceAll=true", relSlash, cnt)
	}
	var next string
	if replaceAll {
		next = strings.ReplaceAll(normContent, normOld, normNew)
	} else {
		next = strings.Replace(normContent, normOld, normNew, 1)
		cnt = 1
	}
	if useCRLF {
		next = strings.ReplaceAll(next, "\n", "\r\n")
	}
	if err := os.WriteFile(absPath, []byte(next), 0o644); err != nil {
		return "", 0, err
	}
	return relSlash, cnt, nil
}

var dangerousCommandPatterns = []struct {
	re     *regexp.Regexp
	reason string
}{
	{regexp.MustCompile(`(?i)\brm\s+-[a-z]*r[a-z]*f|\brm\s+-[a-z]*f[a-z]*r`), "递归强制删除 (rm -rf)"},
	{regexp.MustCompile(`(?i)\bremove-item\b[^\n]*-(recurse|r)\b`), "PowerShell 递归删除 (Remove-Item -Recurse)"},
	{regexp.MustCompile(`(?i)\b(del|erase)\b[^\n]*/(s|q)\b|\brmdir\b[^\n]*/s\b|\brd\b[^\n]*/s\b`), "Windows 递归删除目录/文件"},
	{regexp.MustCompile(`(?i)\b(format|diskpart|bcdedit|cipher\s+/w|mkfs\b|dd\s+if=)`), "磁盘格式化或底层系统破坏命令"},
	{regexp.MustCompile(`(?i)\b(shutdown|restart-computer|stop-computer|reboot)\b`), "关机/重启系统命令"},
	{regexp.MustCompile(`(?i)\breg\s+delete\b`), "删除 Windows 注册表项"},
	{regexp.MustCompile(`(?i)\bgit\s+(reset\s+--hard|clean\s+-[a-z]*f|push\s+[^\n]*--force|\bpush\s+-f\b)`), "不可逆 Git 强推或硬重置操作"},
}

func checkDangerousCommand(cmdText string) (string, bool) {
	for _, pat := range dangerousCommandPatterns {
		if pat.re.MatchString(cmdText) {
			return pat.reason, true
		}
	}
	return "", false
}

type cappedBuf struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (c *cappedBuf) Write(p []byte) (int, error) {
	origLen := len(p)
	if c.limit <= 0 {
		return origLen, nil
	}
	rem := c.limit - c.buf.Len()
	if rem <= 0 {
		c.truncated = true
		return origLen, nil
	}
	if len(p) > rem {
		_, _ = c.buf.Write(p[:rem])
		c.truncated = true
		return origLen, nil
	}
	_, _ = c.buf.Write(p)
	return origLen, nil
}

func (c *cappedBuf) String() string {
	s := strings.TrimSpace(c.buf.String())
	if c.truncated {
		s += "\n…（输出已截断）"
	}
	return s
}

func (s *Server) localToolRunCommand(ctx context.Context, vaultDir, command string, timeoutSec int) (string, int, error) {
	cmdText := strings.TrimSpace(command)
	if cmdText == "" {
		return "", -1, bad("run_command 需要提供 command 参数")
	}
	if reason, blocked := checkDangerousCommand(cmdText); blocked {
		return "", -1, bad("安全护栏已拦截高危命令（" + reason + "）：如需执行请由用户在本地终端手动确认操作")
	}
	if timeoutSec <= 0 {
		timeoutSec = 30
	}
	if timeoutSec < 5 {
		timeoutSec = 5
	}
	if timeoutSec > 90 {
		timeoutSec = 90
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		psScript := "[Console]::OutputEncoding=[System.Text.Encoding]::UTF8; $OutputEncoding=[System.Text.Encoding]::UTF8;\n" + cmdText
		u16 := utf16.Encode([]rune(psScript))
		rawBytes := make([]byte, len(u16)*2)
		for i, v := range u16 {
			rawBytes[i*2] = byte(v)
			rawBytes[i*2+1] = byte(v >> 8)
		}
		encoded := base64.StdEncoding.EncodeToString(rawBytes)
		cmd = exec.CommandContext(runCtx, "powershell", "-NoProfile", "-NonInteractive", "-EncodedCommand", encoded)
	} else {
		cmd = exec.CommandContext(runCtx, "sh", "-c", cmdText)
	}
	hideSubprocessWindow(cmd)
	configureCommandProcessTree(cmd)
	if strings.TrimSpace(vaultDir) != "" {
		if info, err := os.Stat(vaultDir); err == nil && info.IsDir() {
			cmd.Dir = vaultDir
		}
	}
	cmd.Env = append(os.Environ(),
		"NO_COLOR=1",
		"FORCE_COLOR=0",
		"CLICOLOR=0",
		"PYTHONIOENCODING=utf-8",
	)
	stdout := &cappedBuf{limit: maxLocalCmdOutBytes}
	stderr := &cappedBuf{limit: maxLocalCmdOutBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	err := cmd.Run()
	exitCode := 0
	waitDelayDetached := false
	if err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return fmt.Sprintf("命令执行超时（>%ds，已终止子进程树）\nstdout:\n%s\nstderr:\n%s", timeoutSec, stdout.String(), stderr.String()), -1, fmt.Errorf("命令执行超时（%ds）", timeoutSec)
		}
		if errors.Is(runCtx.Err(), context.Canceled) {
			return "命令已取消", -1, runCtx.Err()
		}
		if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 0 {
			// Main process exited 0, only a detached background child kept stdout/stderr open (#447).
			waitDelayDetached = true
		} else {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				exitCode = ee.ExitCode()
			} else {
				return "", -1, err
			}
		}
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("exitCode: %d", exitCode))
	if waitDelayDetached {
		sb.WriteString(" (后台常驻子进程仍持有输出管道，已自动截断等待)")
	}
	if out := stdout.String(); out != "" {
		sb.WriteString("\nstdout:\n")
		sb.WriteString(out)
	}
	if errOut := stderr.String(); errOut != "" {
		sb.WriteString("\nstderr:\n")
		sb.WriteString(errOut)
	}
	if exitCode != 0 {
		return sb.String(), exitCode, fmt.Errorf("命令返回非零退出码 %d", exitCode)
	}
	return sb.String(), 0, nil
}

func buildArticleHarnessToolsGuide(toolMode, vaultDir string) string {
	tm := harnesses.NormalizeToolMode(toolMode)
	if tm == "" {
		tm = "workspace-write"
	}
	dataDir := appdir.Root()
	var sb strings.Builder
	sb.WriteString("【当前宿主环境（手绘风客户端 handraw-client）】\n")
	sb.WriteString("- 你当前运行在「手绘风客户端（handraw-client）」的文章写作工作台内，**不是** Cursor、Codex 或 Claude Code。当用户提到「当前客户端」时，指的就是手绘风客户端本身，切勿擅自修改 Cursor / Codex / Claude Code 的配置（除非用户明确点名要求配置它们）。\n")
	if strings.TrimSpace(vaultDir) != "" {
		sb.WriteString("- 当前文章库工作目录：" + strings.TrimSpace(vaultDir) + "（支持根目录/子目录 AGENTS.md 与 .agents/skills/ 本地 Skill）。\n")
	}
	if strings.TrimSpace(dataDir) != "" {
		sb.WriteString("- 当前客户端数据目录：" + strings.TrimSpace(dataDir) + "（配置文件 settings.json，全局 Skill 目录 skills/，内置插件目录 plugins/）。\n")
	}
	sb.WriteString("- MCP 支持：手绘风客户端原生支持 MCP 服务管理（「设置 → MCP 服务」）。当用户要求将某工具的 MCP 配置进“当前客户端”时，**直接调用内置工具 `configure_mcp`**（会自动保存进内存与 settings.json 并立即做连通测试，无需重启、无需手工写临时脚本或修改 Cursor/Codex 配置）。\n")
	sb.WriteString("- 工具优先原则：如果下方已启用的 MCP 服务已经直接提供了目标能力（例如 `handraw-mark` 已原生提供窗口/网页截图标注、连拍分镜、导出等工具），**必须优先直接调用对应的 MCP 工具**，不要绕路自己编写临时 Chrome/CDP/Playwright/Node 截图脚本！\n\n")
	sb.WriteString(`【可用工具（外部检索 + 本地文章库工具；单次或批量输出 JSON 即可触发）】
当你需要查询外部资料、读取/检索本地文章库文件，或在授权范围内写入文件/运行本地命令行工具时，请只输出一个工具调用 JSON（单次或 {"toolCalls":[...]} 批量均可），系统会立即执行并把真实结果交还给你继续完成任务：
- 搜索外部网页资料：{"tool": "web_search", "query": "搜索关键词"}
- 抓取指定网页/公众号/X 文章正文与图片清单：{"tool": "fetch_url", "url": "https://..."}
- 下载外部图片或文档到文章库：{"tool": "download_file", "url": "https://...", "saveAs": "assets/downloads/文件名.png"}
- 列出当前文章库目录文件：{"tool": "list_files", "path": ".", "maxDepth": 2}
- 读取文章库内指定文本文件：{"tool": "read_file", "path": "相对路径.md", "startLine": 1, "endLine": 200}
- 在文章库内搜索关键词：{"tool": "search_files", "query": "关键词", "path": "."}
- 读取手绘图注（handraw-mark）项目画板清单、标注气泡文案、便签贴纸与表格摘要（不传 projectPath 则自动读取本机最近项目）：{"tool": "read_hmark_project", "projectPath": "可选项目目录"}`)
	if tm == "workspace-write" || tm == "full-access" {
		sb.WriteString(`
- 写入或追加文章库内文件（当前已授权）：{"tool": "write_file", "path": "相对路径.md", "content": "文件内容", "append": false}
- 精确局部修改文章库内文件（推荐，无需整文件重写）：{"tool": "edit_file", "path": "相对路径.md", "oldText": "原精确片段", "newText": "替换后片段", "replaceAll": false}
- 导入手绘图注项目图片到当前文章 ./assets/ 并获取相对路径 Markdown（当前已授权）：{"tool": "import_hmark_images", "projectPath": "可选项目目录", "itemIds": ["可选指定画板id"], "variant": "rendered"}
- 安装/管理当前客户端（手绘风客户端）的 MCP 服务并自动测通（当前已授权，立即生效无需重启）：{"tool": "configure_mcp", "action": "upsert", "id": "handraw-mark", "name": "手绘图注", "transport": "stdio", "command": "可执行文件路径", "args": ["mcp"], "enabled": true}（也支持 action="list" / "remove"）`)
	}
	if tm == "full-access" {
		sb.WriteString(`
- 在当前文章库目录下执行本机命令/CLI（当前已授权，如 handraw-mark、python、git 等）：{"tool": "run_command", "command": "要执行的命令", "timeoutSec": 30}
重要：上述工具会被手绘风客户端宿主程序在本机真实执行并把 stdout/stderr 返回给你！当用户要求运行某个本机 exe/命令或查看本地文件时，必须直接输出 {"tool": "run_command", "command": "..."} 等工具调用 JSON，严禁以“我无法在你的机器上执行命令”为由拒绝。`)
	} else {
		sb.WriteString("\n提示：当前权限模式为 `" + tm + "`，尚未开启本地命令执行（run_command）。如果任务必须执行本机命令行工具，请先简短告知用户可在右侧 AI 助手顶部切换到「⚡ 本地命令」后再试。")
	}
	sb.WriteString("\n注意：下载外部图片后，请直接在文章正文中使用 download_file 返回的本地相对路径（如 ![图注](assets/downloads/xxx.png)）。")
	return sb.String()
}

type mcpToolAlias struct {
	ServerID string
	ToolName string
}

var reSafeToolIdent = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

func sanitizeMCPFuncName(serverID, toolName string) string {
	s := reSafeToolIdent.ReplaceAllString(strings.TrimSpace(serverID), "_")
	t := reSafeToolIdent.ReplaceAllString(strings.TrimSpace(toolName), "_")
	name := "mcp__" + s + "__" + t
	if len(name) > 64 {
		name = name[:64]
	}
	return name
}

// buildArticleHarnessToolDefs constructs native OpenAI function-calling schemas
// for all permitted built-in tools plus every tool from enabled MCP servers (#437).
func (s *Server) buildArticleHarnessToolDefs(ctx context.Context, toolMode string) ([]providers.ToolDef, map[string]mcpToolAlias) {
	tm := harnesses.NormalizeToolMode(toolMode)
	if tm == "" {
		tm = "workspace-write"
	}
	mkFn := func(name, desc string, props map[string]any, required ...string) providers.ToolDef {
		params := map[string]any{
			"type":       "object",
			"properties": props,
		}
		if len(required) > 0 {
			params["required"] = required
		}
		return providers.ToolDef{
			Type: "function",
			Function: providers.ToolFunctionDef{
				Name:        name,
				Description: desc,
				Parameters:  params,
			},
		}
	}

	defs := []providers.ToolDef{
		mkFn("web_search", "搜索外部公开网页资料，返回标题、摘要与链接", map[string]any{
			"query": map[string]any{"type": "string", "description": "搜索关键词"},
		}, "query"),
		mkFn("fetch_url", "抓取指定网页、微信公众号或 X/Twitter 文章正文与图片清单", map[string]any{
			"url": map[string]any{"type": "string", "description": "目标 http/https 链接"},
		}, "url"),
		mkFn("download_file", "下载外部图片或文件保存到当前文章库相对路径", map[string]any{
			"url":    map[string]any{"type": "string", "description": "外部文件 URL"},
			"saveAs": map[string]any{"type": "string", "description": "保存的相对路径，例如 assets/downloads/demo.png"},
		}, "url"),
		mkFn("list_files", "列出当前文章库目录内的文件和子目录", map[string]any{
			"path":     map[string]any{"type": "string", "description": "文章库内相对目录路径，默认 ."},
			"maxDepth": map[string]any{"type": "integer", "description": "遍历最大深度 1~5，默认 2"},
		}),
		mkFn("read_file", "读取当前文章库内指定文本文件的内容", map[string]any{
			"path":      map[string]any{"type": "string", "description": "文章库内相对文件路径"},
			"startLine": map[string]any{"type": "integer", "description": "起始行号（从 1 开始）"},
			"endLine":   map[string]any{"type": "integer", "description": "结束行号"},
		}, "path"),
		mkFn("search_files", "在当前文章库内按关键词检索文本行", map[string]any{
			"query": map[string]any{"type": "string", "description": "要搜索的关键词"},
			"path":  map[string]any{"type": "string", "description": "限定子目录，默认 ."},
		}, "query"),
		mkFn("read_hmark_project", "读取手绘图注（handraw-mark）项目的画板清单、气泡标注文案、便签贴纸和表格内容", map[string]any{
			"projectPath": map[string]any{"type": "string", "description": "handraw-mark 项目文件夹路径或 project.hmark.json 路径；留空时自动读取本机最近项目"},
		}),
	}

	if tm == "workspace-write" || tm == "full-access" {
		defs = append(defs,
			mkFn("import_hmark_images", "将手绘图注（handraw-mark）项目的最新标注成品图导入当前文章 ./assets/ 目录并返回可嵌入正文的 Markdown 图片语法", map[string]any{
				"projectPath": map[string]any{"type": "string", "description": "handraw-mark 项目目录路径；留空则读取本机最近项目"},
				"itemIds":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "可选，仅导入指定的画板 item id 列表；留空导入全部"},
				"variant":     map[string]any{"type": "string", "description": "rendered（默认，含箭头与标注成品图）或 raw（原始底图）"},
			}),
			mkFn("write_file", "在当前文章库内创建、覆写或追加文本文件", map[string]any{
				"path":    map[string]any{"type": "string", "description": "文章库内相对路径"},
				"content": map[string]any{"type": "string", "description": "要写入的完整文本内容"},
				"append":  map[string]any{"type": "boolean", "description": "true 为追加，默认 false 覆写"},
			}, "path", "content"),
			mkFn("edit_file", "对当前文章库内文本文件做精确局部替换（无需重写整文件）", map[string]any{
				"path":       map[string]any{"type": "string", "description": "文章库内相对路径"},
				"oldText":    map[string]any{"type": "string", "description": "文件中精确存在的原始片段"},
				"newText":    map[string]any{"type": "string", "description": "替换后的新片段"},
				"replaceAll": map[string]any{"type": "boolean", "description": "是否替换全部匹配项，默认 false"},
			}, "path", "oldText", "newText"),
			mkFn("configure_mcp", "管理当前客户端（手绘风客户端）的 MCP 服务配置（立即生效并自动连通测试，无需重启）", map[string]any{
				"action":    map[string]any{"type": "string", "description": "操作类型：upsert | list | remove"},
				"id":        map[string]any{"type": "string", "description": "MCP 服务唯一标识，例如 handraw-mark"},
				"name":      map[string]any{"type": "string", "description": "显示名称，例如 手绘图注"},
				"transport": map[string]any{"type": "string", "description": "传输方式：stdio 或 http"},
				"command":   map[string]any{"type": "string", "description": "stdio 可执行文件路径"},
				"args":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "stdio 启动参数数组"},
				"url":       map[string]any{"type": "string", "description": "http MCP 服务地址"},
				"enabled":   map[string]any{"type": "boolean", "description": "是否启用，默认 true"},
			}, "action"),
		)
	}
	if tm == "full-access" {
		defs = append(defs, mkFn("run_command", "在当前文章库工作目录下执行本机 PowerShell/Shell 命令或 CLI（如 handraw-mark、python、git 等）", map[string]any{
			"command":    map[string]any{"type": "string", "description": "要执行的命令行"},
			"timeoutSec": map[string]any{"type": "integer", "description": "超时秒数（5~90，默认 30）"},
		}, "command"))
	}

	aliases := map[string]mcpToolAlias{}
	for _, cfg := range settings.Get().MCPServers {
		if !cfg.Enabled {
			continue
		}
		pCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		pr := mcpclient.CachedProbe(pCtx, cfg)
		cancel()
		if !pr.OK {
			continue
		}
		for _, mt := range pr.Tools {
			fnName := sanitizeMCPFuncName(cfg.ID, mt.Name)
			aliases[fnName] = mcpToolAlias{ServerID: cfg.ID, ToolName: mt.Name}
			var schemaMap map[string]any
			if len(mt.InputSchema) > 0 {
				_ = json.Unmarshal(mt.InputSchema, &schemaMap)
			}
			if schemaMap == nil {
				schemaMap = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			if _, hasType := schemaMap["type"]; !hasType {
				schemaMap["type"] = "object"
			}
			desc := strings.TrimSpace(mt.Description)
			if desc == "" {
				desc = fmt.Sprintf("MCP 工具 %s/%s", cfg.ID, mt.Name)
			} else {
				desc = fmt.Sprintf("[MCP %s] %s", cfg.ID, desc)
			}
			defs = append(defs, providers.ToolDef{
				Type: "function",
				Function: providers.ToolFunctionDef{
					Name:        fnName,
					Description: desc,
					Parameters:  schemaMap,
				},
			})
		}
	}
	return defs, aliases
}

func convertNativeToolCall(ntc providers.ToolCall, aliases map[string]mcpToolAlias) (harnessToolCall, bool) {
	fn := strings.TrimSpace(ntc.Function.Name)
	rawArgs := strings.TrimSpace(ntc.Function.Arguments)
	if rawArgs == "" {
		rawArgs = "{}"
	}
	if alias, ok := aliases[fn]; ok {
		var argObj map[string]any
		_ = json.Unmarshal([]byte(rawArgs), &argObj)
		return harnessToolCall{
			Tool:      "mcp_call",
			Server:    alias.ServerID,
			Name:      alias.ToolName,
			Arguments: argObj,
		}, true
	}
	var tc harnessToolCall
	_ = json.Unmarshal([]byte(rawArgs), &tc)
	tc.Tool = fn
	valid := filterValidHarnessToolCalls([]harnessToolCall{tc})
	if len(valid) == 0 {
		return harnessToolCall{}, false
	}
	return valid[0], true
}
