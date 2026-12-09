package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/harnesses"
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
	if err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return fmt.Sprintf("命令执行超时（>%ds）\nstdout:\n%s\nstderr:\n%s", timeoutSec, stdout.String(), stderr.String()), -1, fmt.Errorf("命令执行超时（%ds）", timeoutSec)
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			exitCode = ee.ExitCode()
		} else {
			return "", -1, err
		}
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("exitCode: %d", exitCode))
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
	sb.WriteString("- MCP 支持：手绘风客户端原生支持 MCP 服务管理（「设置 → MCP 服务」）。当用户要求将某工具的 MCP 配置进“当前客户端”时，**直接调用内置工具 `configure_mcp`**（会自动保存进内存与 settings.json 并立即做连通测试，无需重启、无需手工写临时脚本或修改 Cursor/Codex 配置）。\n\n")
	sb.WriteString(`【可用工具（外部检索 + 本地文章库工具；单次或批量输出 JSON 即可触发）】
当你需要查询外部资料、读取/检索本地文章库文件，或在授权范围内写入文件/运行本地命令行工具时，请只输出一个工具调用 JSON（单次或 {"toolCalls":[...]} 批量均可），系统会立即执行并把真实结果交还给你继续完成任务：
- 搜索外部网页资料：{"tool": "web_search", "query": "搜索关键词"}
- 抓取指定网页/公众号/X 文章正文与图片清单：{"tool": "fetch_url", "url": "https://..."}
- 下载外部图片或文档到文章库：{"tool": "download_file", "url": "https://...", "saveAs": "assets/downloads/文件名.png"}
- 列出当前文章库目录文件：{"tool": "list_files", "path": ".", "maxDepth": 2}
- 读取文章库内指定文本文件：{"tool": "read_file", "path": "相对路径.md", "startLine": 1, "endLine": 200}
- 在文章库内搜索关键词：{"tool": "search_files", "query": "关键词", "path": "."}`)
	if tm == "workspace-write" || tm == "full-access" {
		sb.WriteString(`
- 写入或追加文章库内文件（当前已授权）：{"tool": "write_file", "path": "相对路径.md", "content": "文件内容", "append": false}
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
