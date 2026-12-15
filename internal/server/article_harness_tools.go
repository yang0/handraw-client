package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/providers"
)

const (
	maxHarnessToolsPerHop    = 4
	maxHarnessDownloadBytes  = 20 << 20 // 20 MiB per downloaded external file
	maxHarnessFetchedBodyRun = 5000
)

var maxHarnessToolHops = 20

var searchEndpointOverrideForTest string

type harnessResearchStep struct {
	Tool      string `json:"tool"` // web_search | fetch_url | download_file | list_files | read_file | search_files | write_file | edit_file | run_command | mcp_call
	Target    string `json:"target"`
	Platform  string `json:"platform,omitempty"`
	Title     string `json:"title,omitempty"`
	SavedAs   string `json:"savedAs,omitempty"`
	OK        bool   `json:"ok"`
	Note      string `json:"note,omitempty"`
	ElapsedMs int64  `json:"elapsedMs,omitempty"`
	Preview   string `json:"preview,omitempty"`
	Diff      string `json:"diff,omitempty"`
}

type harnessTokenUsage struct {
	InputTokens       int  `json:"inputTokens"`
	OutputTokens      int  `json:"outputTokens"`
	CacheReadTokens   int  `json:"cacheReadTokens,omitempty"`
	TotalTokens       int  `json:"totalTokens"`
	Hops              int  `json:"hops,omitempty"`
	Estimated         bool `json:"estimated,omitempty"`
	PrunedToolOutputs int  `json:"prunedToolOutputs,omitempty"`
}

type harnessDownloadedFile struct {
	URL         string `json:"url"`
	Path        string `json:"path"` // vault-relative forward-slash path
	Bytes       int    `json:"bytes"`
	ContentType string `json:"contentType,omitempty"`
}

type harnessToolCall struct {
	Tool       string            `json:"tool"`
	Query      string            `json:"query,omitempty"`
	URL        string            `json:"url,omitempty"`
	SaveAs     string            `json:"saveAs,omitempty"`
	Path       string            `json:"path,omitempty"`
	Content    string            `json:"content,omitempty"`
	Append     bool              `json:"append,omitempty"`
	OldText    string            `json:"oldText,omitempty"`
	NewText    string            `json:"newText,omitempty"`
	ReplaceAll bool              `json:"replaceAll,omitempty"`
	StartLine  int               `json:"startLine,omitempty"`
	EndLine    int               `json:"endLine,omitempty"`
	MaxDepth   int               `json:"maxDepth,omitempty"`
	Command    string            `json:"command,omitempty"`
	TimeoutSec int               `json:"timeoutSec,omitempty"`
	Server     string            `json:"server,omitempty"`
	Name       string            `json:"name,omitempty"`
	Arguments  map[string]any    `json:"arguments,omitempty"`
	Action     string            `json:"action,omitempty"`
	ID         string            `json:"id,omitempty"`
	Transport   string            `json:"transport,omitempty"`
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Enabled     *bool             `json:"enabled,omitempty"`
	ProjectPath string            `json:"projectPath,omitempty"`
	ItemIDs     []string          `json:"itemIds,omitempty"`
	Variant     string            `json:"variant,omitempty"`
}

type harnessResearchTracker struct {
	VaultDir        string
	ActiveFile      string
	ToolMode        string // "read-only" | "workspace-write" | "full-access" (#435)
	TraceID         string // client-generated traceId for live SSE step stream (#437)
	SessionKey      string // session identifier for per-session approval memory (#440)
	RequireApproval bool   // prompt user before mutating tools (#440)
	Steps           []harnessResearchStep
	DownloadedFiles []harnessDownloadedFile
	PreFetchedURLs  map[string]bool
	VaultModified   bool
	Usage           harnessTokenUsage
}

var (
	reInstructionURL = regexp.MustCompile(`https?://[^\s<>"'\)\]\` + "`" + `]+`)
	reDDGLink        = regexp.MustCompile(`(?is)<a[^>]*class="[^"]*result__a[^"]*"[^>]*href="([^"]+)"[^>]*>(.*?)</a>`)
	reDDGSnippet     = regexp.MustCompile(`(?is)<a[^>]*class="[^"]*result__snippet[^"]*"[^>]*>(.*?)</a>|<div[^>]*class="[^"]*result__snippet[^"]*"[^>]*>(.*?)</div>`)
)

func extractInstructionURLs(text string, maxCount int) []string {
	if maxCount <= 0 {
		maxCount = 3
	}
	raws := reInstructionURL.FindAllString(text, maxCount*2)
	out := make([]string, 0, maxCount)
	seen := map[string]bool{}
	for _, raw := range raws {
		clean := strings.TrimRight(strings.TrimSpace(raw), ".,;:!?，。；：！？")
		if clean == "" || seen[clean] {
			continue
		}
		u, err := url.Parse(clean)
		if err != nil || validatePublicHTTPURL(u) != nil {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
		if len(out) >= maxCount {
			break
		}
	}
	return out
}

func (s *Server) searchExternalWeb(ctx context.Context, query string) (string, int, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return "", 0, bad("搜索关键词不能为空")
	}
	target := "https://html.duckduckgo.com/html/?q=" + url.QueryEscape(q)
	if strings.TrimSpace(searchEndpointOverrideForTest) != "" {
		sep := "?"
		if strings.Contains(searchEndpointOverrideForTest, "?") {
			sep = "&"
		}
		target = searchEndpointOverrideForTest + sep + "q=" + url.QueryEscape(q)
	}
	u, err := url.Parse(target)
	if err != nil {
		return "", 0, err
	}
	if err := validatePublicHTTPURL(u); err != nil {
		return "", 0, err
	}
	hc := newSafeExtractHTTPClient(12 * time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	resp, err := hc.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", 0, fmt.Errorf("搜索服务返回 HTTP %d", resp.StatusCode)
	}
	rawBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", 0, err
	}
	doc := string(rawBytes)

	cleanHTMLText := func(s string) string {
		s = reHTMLTags.ReplaceAllString(s, " ")
		s = html.UnescapeString(s)
		return strings.TrimSpace(reMultiSpaces.ReplaceAllString(s, " "))
	}
	unwrapDDGURL := func(rawHref string) string {
		h := strings.TrimSpace(html.UnescapeString(rawHref))
		if strings.HasPrefix(h, "//") {
			h = "https:" + h
		}
		if pu, pErr := url.Parse(h); pErr == nil {
			if uddg := pu.Query().Get("uddg"); uddg != "" {
				return uddg
			}
		}
		return h
	}

	links := reDDGLink.FindAllStringSubmatch(doc, 8)
	snips := reDDGSnippet.FindAllStringSubmatch(doc, 8)
	if len(links) == 0 {
		return "未从公开搜索索引匹配到直接结果，可改换更具体的英文/中文关键词，或直接提供目标网页/公众号/X 链接。", 0, nil
	}

	var sb strings.Builder
	sb.WriteString("搜索关键词：")
	sb.WriteString(q)
	sb.WriteString("\n")
	count := 0
	for i, lm := range links {
		if i >= 6 || len(lm) < 3 {
			break
		}
		linkURL := unwrapDDGURL(lm[1])
		title := cleanHTMLText(lm[2])
		snip := ""
		if i < len(snips) {
			snip = cleanHTMLText(firstStr(snips[i][1], snips[i][2]))
		}
		count++
		sb.WriteString(fmt.Sprintf("\n%d. **%s**\n   链接：%s\n", count, firstStr(title, linkURL), linkURL))
		if snip != "" {
			sb.WriteString("   摘要：" + snip + "\n")
		}
	}
	return strings.TrimSpace(sb.String()), count, nil
}

func (s *Server) fetchExternalURLContext(ctx context.Context, rawURL string) (string, *ExtractedInspiration, error) {
	ex, err := s.extractInspirationFromURL(ctx, rawURL)
	if err != nil {
		return "", nil, err
	}
	var sb strings.Builder
	sb.WriteString("来源平台：")
	sb.WriteString(firstStr(ex.Platform, "web"))
	if ex.Title != "" {
		sb.WriteString("\n标题：" + ex.Title)
	}
	if ex.Author != "" {
		sb.WriteString("\n作者：" + ex.Author)
	}
	sb.WriteString("\n原文链接：" + firstStr(ex.SourceURL, rawURL))
	if ex.Warning != "" {
		sb.WriteString("\n提示：" + ex.Warning)
	}
	body := strings.TrimSpace(ex.Text)
	if r := []rune(body); len(r) > maxHarnessFetchedBodyRun {
		body = string(r[:maxHarnessFetchedBodyRun]) + "\n…（原文已截断）"
	}
	if body != "" {
		sb.WriteString("\n\n【正文内容】\n")
		sb.WriteString(body)
	}
	if len(ex.Images) > 0 {
		sb.WriteString("\n\n【页面提取到的图片链接（如需嵌入文章，请先用 download_file 下载到本地 assets/ 再引用）】")
		limit := len(ex.Images)
		if limit > 12 {
			limit = 12
		}
		for i := 0; i < limit; i++ {
			sb.WriteString(fmt.Sprintf("\n- %s", ex.Images[i]))
		}
	}
	return strings.TrimSpace(sb.String()), ex, nil
}

func inferExternalDownloadExt(rawURL, ct string) string {
	lowCT := strings.ToLower(strings.TrimSpace(strings.Split(ct, ";")[0]))
	switch lowCT {
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/svg+xml":
		return ".svg"
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	case "video/quicktime":
		return ".mov"
	case "video/x-m4v":
		return ".m4v"
	case "application/pdf":
		return ".pdf"
	case "text/markdown":
		return ".md"
	case "application/json":
		return ".json"
	case "text/plain":
		return ".txt"
	}
	if u, err := url.Parse(rawURL); err == nil {
		if fmtParam := strings.ToLower(strings.TrimSpace(u.Query().Get("wx_fmt"))); fmtParam != "" {
			switch fmtParam {
			case "jpeg", "jpg":
				return ".jpg"
			case "png", "webp", "gif":
				return "." + fmtParam
			}
		}
		if fParam := strings.ToLower(strings.TrimSpace(u.Query().Get("format"))); fParam != "" {
			switch fParam {
			case "jpg", "jpeg":
				return ".jpg"
			case "png", "webp":
				return "." + fParam
			}
		}
		ext := strings.ToLower(filepath.Ext(u.Path))
		if kind, _ := classifyVaultFileKind("x" + ext); kind != "" {
			return ext
		}
	}
	if strings.HasPrefix(lowCT, "image/") {
		return ".png"
	}
	return ""
}

func (s *Server) downloadExternalFileToVault(ctx context.Context, vaultDir, rawURL, saveAs string) (harnessDownloadedFile, error) {
	return s.downloadExternalFileToVaultWithLimit(ctx, vaultDir, rawURL, saveAs, maxHarnessDownloadBytes, 25*time.Second)
}

func (s *Server) downloadExternalFileToVaultWithLimit(ctx context.Context, vaultDir, rawURL, saveAs string, maxBytes int64, timeout time.Duration) (harnessDownloadedFile, error) {
	if maxBytes <= 0 {
		maxBytes = maxHarnessDownloadBytes
	}
	if timeout <= 0 {
		timeout = 25 * time.Second
	}
	if strings.TrimSpace(vaultDir) == "" {
		return harnessDownloadedFile{}, bad("当前未配置文章库根目录，无法保存外部文件")
	}
	cleaned, ok := isBareURL(rawURL)
	if !ok {
		return harnessDownloadedFile{}, bad("下载链接无效，必须以 http:// 或 https:// 开头")
	}
	u, err := url.Parse(cleaned)
	if err != nil {
		return harnessDownloadedFile{}, bad("下载链接格式无效")
	}
	if err := validatePublicHTTPURL(u); err != nil {
		return harnessDownloadedFile{}, bad(err.Error())
	}

	hc := newSafeExtractHTTPClient(timeout)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cleaned, nil)
	if err != nil {
		return harnessDownloadedFile{}, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36")
	hostLow := strings.ToLower(u.Hostname())
	switch {
	case strings.Contains(hostLow, "mmbiz.") || strings.Contains(hostLow, "weixin.qq.com") || strings.Contains(hostLow, "qpic.cn"):
		req.Header.Set("Referer", "https://mp.weixin.qq.com/")
	case strings.Contains(hostLow, "twimg.com") || strings.Contains(hostLow, "x.com") || strings.Contains(hostLow, "twitter.com"):
		req.Header.Set("Referer", "https://x.com/")
	}

	resp, err := hc.Do(req)
	if err != nil {
		return harnessDownloadedFile{}, bad("下载外部文件失败：" + err.Error())
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return harnessDownloadedFile{}, bad(fmt.Sprintf("下载外部文件返回 HTTP %d", resp.StatusCode))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return harnessDownloadedFile{}, bad("读取下载流失败：" + err.Error())
	}
	if len(data) == 0 {
		return harnessDownloadedFile{}, bad("下载的文件为空")
	}
	if int64(len(data)) > maxBytes {
		return harnessDownloadedFile{}, bad(fmt.Sprintf("外部文件超过 %dMB 限制，已中止下载", maxBytes>>20))
	}

	ct := strings.TrimSpace(resp.Header.Get("Content-Type"))
	ext := inferExternalDownloadExt(cleaned, ct)
	if ext == "" {
		sniff := strings.ToLower(http.DetectContentType(data))
		ext = inferExternalDownloadExt(cleaned, sniff)
		if ext == "" {
			return harnessDownloadedFile{}, bad("不支持的文件类型：" + firstStr(ct, sniff, "unknown"))
		}
	}

	targetRel := strings.TrimSpace(strings.ReplaceAll(saveAs, "\\", "/"))
	targetRel = strings.TrimLeft(targetRel, "/")
	if targetRel == "" {
		base := filepath.Base(u.Path)
		stem := strings.TrimSuffix(base, filepath.Ext(base))
		stem = strings.Map(func(r rune) rune {
			if strings.ContainsRune(`<>:"/\|?* `, r) {
				return '-'
			}
			return r
		}, strings.TrimSpace(stem))
		if stem == "" || stem == "." || stem == ".." {
			sum := sha256.Sum256([]byte(cleaned))
			stem = "file-" + hex.EncodeToString(sum[:4])
		}
		if r := []rune(stem); len(r) > 36 {
			stem = string(r[:36])
		}
		targetRel = "assets/downloads/" + stem + ext
	} else if filepath.Ext(targetRel) == "" {
		targetRel += ext
	}

	absPath, normRel, err := resolveVaultRelPathWithOpts(vaultDir, targetRel, false, true)
	if err != nil {
		return harnessDownloadedFile{}, err
	}
	// Ensure non-empty unique filename if collision exists.
	if _, stErr := os.Stat(absPath); stErr == nil {
		dirRel := filepath.ToSlash(filepath.Dir(filepath.FromSlash(normRel)))
		curExt := filepath.Ext(normRel)
		stem := strings.TrimSuffix(filepath.Base(normRel), curExt)
		for i := 2; i <= 50; i++ {
			candRel := fmt.Sprintf("%s-%d%s", stem, i, curExt)
			if dirRel != "." && dirRel != "" {
				candRel = dirRel + "/" + candRel
			}
			if cAbs, cNorm, cErr := resolveVaultRelPathWithOpts(vaultDir, candRel, false, true); cErr == nil {
				if _, e2 := os.Stat(cAbs); os.IsNotExist(e2) {
					absPath, normRel = cAbs, cNorm
					break
				}
			}
		}
	}

	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return harnessDownloadedFile{}, err
	}
	if err := os.WriteFile(absPath, data, 0o644); err != nil {
		return harnessDownloadedFile{}, err
	}

	return harnessDownloadedFile{
		URL:         cleaned,
		Path:        normRel,
		Bytes:       len(data),
		ContentType: ct,
	}, nil
}

var (
	// Tolerant DeepSeek DSML patterns matching <｜DSML｜...>, <|DSML|...>, and < | | DSML | | ...> (#436, #443)
	reDSMLInvoke  = regexp.MustCompile(`(?is)<\s*[｜|][｜|\s]*DSML[｜|\s]*[｜|]\s*invoke\s+name="([^"]+)"[^>]*>([\s\S]*?)<\s*/\s*[｜|][｜|\s]*DSML[｜|\s]*[｜|]\s*invoke\s*>`)
	reDSMLParam   = regexp.MustCompile(`(?is)<\s*[｜|][｜|\s]*DSML[｜|\s]*[｜|]\s*parameter\s+name="([^"]+)"[^>]*>([\s\S]*?)<\s*/\s*[｜|][｜|\s]*DSML[｜|\s]*[｜|]\s*parameter\s*>`)
	reDSMLBlock   = regexp.MustCompile(`(?is)<\s*[｜|][｜|\s]*DSML[｜|\s]*[｜|]\s*(?:function_)?calls\s*>[\s\S]*?(?:<\s*/\s*[｜|][｜|\s]*DSML[｜|\s]*[｜|]\s*(?:function_)?calls\s*>|$)`)
	reDSMLTagLine = regexp.MustCompile(`(?is)<\s*/?\s*[｜|][｜|\s]*DSML[｜|\s]*[｜|][^>]*>`)
	reToolCallXML = regexp.MustCompile(`(?is)<(?:tool_call|function_calls)\b[^>]*>([\s\S]*?)</(?:tool_call|function_calls)>`)
)

func parseDSMLToolCalls(raw string) []harnessToolCall {
	return parseDSMLToolCallsWithAliases(raw, nil)
}

func parseDSMLToolCallsWithAliases(raw string, mcpAliases map[string]mcpToolAlias) []harnessToolCall {
	matches := reDSMLInvoke.FindAllStringSubmatch(raw, maxHarnessToolsPerHop)
	if len(matches) == 0 {
		return nil
	}
	var calls []harnessToolCall
	for _, m := range matches {
		name := strings.TrimSpace(m[1])
		body := m[2]
		if name == "" {
			continue
		}
		tc := harnessToolCall{Tool: name}
		rawArgs := map[string]any{}
		pMatches := reDSMLParam.FindAllStringSubmatch(body, -1)
		for _, pm := range pMatches {
			k := strings.TrimSpace(pm[1])
			v := pm[2]
			rawArgs[k] = v
			switch strings.ToLower(k) {
			case "query":
				tc.Query = strings.TrimSpace(v)
			case "url":
				tc.URL = strings.TrimSpace(v)
			case "saveas":
				tc.SaveAs = strings.TrimSpace(v)
			case "path":
				tc.Path = strings.TrimSpace(v)
			case "content":
				tc.Content = v
			case "append":
				tc.Append = strings.EqualFold(strings.TrimSpace(v), "true")
			case "oldtext":
				tc.OldText = v
			case "newtext":
				tc.NewText = v
			case "replaceall":
				tc.ReplaceAll = strings.EqualFold(strings.TrimSpace(v), "true")
			case "startline":
				_, _ = fmt.Sscanf(strings.TrimSpace(v), "%d", &tc.StartLine)
			case "endline":
				_, _ = fmt.Sscanf(strings.TrimSpace(v), "%d", &tc.EndLine)
			case "maxdepth":
				_, _ = fmt.Sscanf(strings.TrimSpace(v), "%d", &tc.MaxDepth)
			case "command":
				tc.Command = strings.TrimSpace(v)
			case "timeoutsec":
				_, _ = fmt.Sscanf(strings.TrimSpace(v), "%d", &tc.TimeoutSec)
			case "server":
				tc.Server = strings.TrimSpace(v)
			case "name":
				tc.Name = strings.TrimSpace(v)
			case "action":
				tc.Action = strings.TrimSpace(v)
			case "id":
				tc.ID = strings.TrimSpace(v)
			case "transport":
				tc.Transport = strings.TrimSpace(v)
			case "enabled":
				b := strings.EqualFold(strings.TrimSpace(v), "true")
				tc.Enabled = &b
			case "args":
				var arr []string
				if json.Unmarshal([]byte(strings.TrimSpace(v)), &arr) == nil {
					tc.Args = arr
				} else if strings.TrimSpace(v) != "" {
					tc.Args = strings.Fields(strings.TrimSpace(v))
				}
			case "arguments":
				var obj map[string]any
				if json.Unmarshal([]byte(strings.TrimSpace(v)), &obj) == nil {
					tc.Arguments = obj
				}
			case "env":
				var obj map[string]string
				if json.Unmarshal([]byte(strings.TrimSpace(v)), &obj) == nil {
					tc.Env = obj
				}
			case "headers":
				var obj map[string]string
				if json.Unmarshal([]byte(strings.TrimSpace(v)), &obj) == nil {
					tc.Headers = obj
				}
			}
		}
		// Resolve native-style mcp__<server>__<tool> names emitted inside DSML XML (#443).
		if alias, ok := mcpAliases[name]; ok {
			tc.Tool = "mcp_call"
			tc.Server = alias.ServerID
			tc.Name = alias.ToolName
			if len(tc.Arguments) == 0 && len(rawArgs) > 0 {
				tc.Arguments = rawArgs
			}
		}
		calls = append(calls, tc)
	}
	return filterValidHarnessToolCalls(calls)
}

func filterValidHarnessToolCalls(calls []harnessToolCall) []harnessToolCall {
	valid := make([]harnessToolCall, 0, len(calls))
	for _, c := range calls {
		low := strings.ToLower(strings.TrimSpace(c.Tool))
		if strings.HasPrefix(low, "mcp:") && strings.Contains(c.Tool[4:], "/") {
			parts := strings.SplitN(c.Tool[4:], "/", 2)
			c.Tool = "mcp_call"
			c.Server = strings.TrimSpace(parts[0])
			c.Name = strings.TrimSpace(parts[1])
			valid = append(valid, c)
			continue
		}
		c.Tool = low
		switch c.Tool {
		case "web_search", "fetch_url", "download_file",
			"list_files", "read_file", "search_files", "write_file", "edit_file", "run_command", "mcp_call", "configure_mcp",
			"read_hmark_project", "import_hmark_images":
			valid = append(valid, c)
		}
	}
	return valid
}

func parseHarnessToolCalls(raw string) []harnessToolCall {
	return parseHarnessToolCallsWithAliases(raw, nil)
}

func parseHarnessToolCallsWithAliases(raw string, mcpAliases map[string]mcpToolAlias) []harnessToolCall {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	// 1. DeepSeek native DSML XML tool-call blocks (<｜DSML｜ invoke ...> or < | | DSML | | invoke ...>) (#436, #443).
	if strings.Contains(strings.ToUpper(trimmed), "DSML") && strings.Contains(strings.ToLower(trimmed), "invoke") {
		if dsmlCalls := parseDSMLToolCallsWithAliases(trimmed, mcpAliases); len(dsmlCalls) > 0 {
			return dsmlCalls
		}
	}
	// 2. Qwen / Hermes / generic <tool_call>{"name": "...", "arguments": {...}}</tool_call> XML blocks (#443).
	if tcMatches := reToolCallXML.FindAllStringSubmatch(trimmed, maxHarnessToolsPerHop); len(tcMatches) > 0 {
		var xmlCalls []harnessToolCall
		for _, m := range tcMatches {
			inner := strings.TrimSpace(m[1])
			var qtc struct {
				Name      string         `json:"name"`
				Tool      string         `json:"tool"`
				Arguments map[string]any `json:"arguments"`
			}
			if json.Unmarshal([]byte(inner), &qtc) == nil {
				fnName := firstStr(qtc.Name, qtc.Tool)
				if fnName != "" {
					argsBytes, _ := json.Marshal(qtc.Arguments)
					if conv, ok := convertNativeToolCall(providers.ToolCall{
						Function: providers.ToolCallFunction{Name: fnName, Arguments: string(argsBytes)},
					}, mcpAliases); ok {
						xmlCalls = append(xmlCalls, conv)
					}
				}
			}
		}
		if len(xmlCalls) > 0 {
			return filterValidHarnessToolCalls(xmlCalls)
		}
	}
	cand := stripJSONCandidate(trimmed)
	if cand == "" {
		return nil
	}
	var single struct {
		Tool       string            `json:"tool"`
		Query      string            `json:"query"`
		URL        string            `json:"url"`
		SaveAs     string            `json:"saveAs"`
		Path       string            `json:"path"`
		Content    string            `json:"content"`
		Append     bool              `json:"append"`
		OldText    string            `json:"oldText"`
		NewText    string            `json:"newText"`
		ReplaceAll bool              `json:"replaceAll"`
		StartLine  int               `json:"startLine"`
		EndLine    int               `json:"endLine"`
		MaxDepth   int               `json:"maxDepth"`
		Command    string            `json:"command"`
		TimeoutSec int               `json:"timeoutSec"`
		Server     string            `json:"server"`
		Name       string            `json:"name"`
		Arguments  map[string]any    `json:"arguments"`
		Action     string            `json:"action"`
		ID         string            `json:"id"`
		Transport  string            `json:"transport"`
		Args       []string          `json:"args"`
		Env        map[string]string `json:"env"`
		Headers    map[string]string `json:"headers"`
		Enabled    *bool             `json:"enabled"`
		ToolCalls  []harnessToolCall `json:"toolCalls"`
	}
	if json.Unmarshal([]byte(cand), &single) != nil {
		return nil
	}
	var calls []harnessToolCall
	if single.Tool != "" {
		calls = append(calls, harnessToolCall{
			Tool:       strings.TrimSpace(single.Tool),
			Query:      strings.TrimSpace(single.Query),
			URL:        strings.TrimSpace(single.URL),
			SaveAs:     strings.TrimSpace(single.SaveAs),
			Path:       strings.TrimSpace(single.Path),
			Content:    single.Content,
			Append:     single.Append,
			OldText:    single.OldText,
			NewText:    single.NewText,
			ReplaceAll: single.ReplaceAll,
			StartLine:  single.StartLine,
			EndLine:    single.EndLine,
			MaxDepth:   single.MaxDepth,
			Command:    strings.TrimSpace(single.Command),
			TimeoutSec: single.TimeoutSec,
			Server:     strings.TrimSpace(single.Server),
			Name:       strings.TrimSpace(single.Name),
			Arguments:  single.Arguments,
			Action:     strings.TrimSpace(single.Action),
			ID:         strings.TrimSpace(single.ID),
			Transport:  strings.TrimSpace(single.Transport),
			Args:       single.Args,
			Env:        single.Env,
			Headers:    single.Headers,
			Enabled:    single.Enabled,
		})
	}
	for _, tc := range single.ToolCalls {
		tName := strings.TrimSpace(tc.Tool)
		if tName == "" {
			continue
		}
		calls = append(calls, harnessToolCall{
			Tool:       tName,
			Query:      strings.TrimSpace(tc.Query),
			URL:        strings.TrimSpace(tc.URL),
			SaveAs:     strings.TrimSpace(tc.SaveAs),
			Path:       strings.TrimSpace(tc.Path),
			Content:    tc.Content,
			Append:     tc.Append,
			OldText:    tc.OldText,
			NewText:    tc.NewText,
			ReplaceAll: tc.ReplaceAll,
			StartLine:  tc.StartLine,
			EndLine:    tc.EndLine,
			MaxDepth:   tc.MaxDepth,
			Command:    strings.TrimSpace(tc.Command),
			TimeoutSec: tc.TimeoutSec,
			Server:     strings.TrimSpace(tc.Server),
			Name:       strings.TrimSpace(tc.Name),
			Arguments:  tc.Arguments,
			Action:     strings.TrimSpace(tc.Action),
			ID:         strings.TrimSpace(tc.ID),
			Transport:  strings.TrimSpace(tc.Transport),
			Args:       tc.Args,
			Env:        tc.Env,
			Headers:    tc.Headers,
			Enabled:    tc.Enabled,
		})
		if len(calls) >= maxHarnessToolsPerHop {
			break
		}
	}
	return filterValidHarnessToolCalls(calls)
}

func (s *Server) preFetchInstructionURLs(ctx context.Context, instruction string, tracker *harnessResearchTracker) string {
	urls := extractInstructionURLs(instruction, 3)
	if len(urls) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, u := range urls {
		if tracker != nil && tracker.PreFetchedURLs[u] {
			continue
		}
		body, ex, err := s.fetchExternalURLContext(ctx, u)
		if tracker != nil {
			tracker.PreFetchedURLs[u] = true
			step := harnessResearchStep{
				Tool:   "fetch_url",
				Target: u,
				OK:     err == nil,
			}
			if ex != nil {
				step.Platform = ex.Platform
				step.Title = ex.Title
			}
			if err != nil {
				step.Note = err.Error()
			}
			tracker.Steps = append(tracker.Steps, step)
		}
		if err != nil {
			sb.WriteString(fmt.Sprintf("\n\n<external_url_fetch url=%q status=\"error\">\n%s\n</external_url_fetch>", u, err.Error()))
			continue
		}
		sb.WriteString(fmt.Sprintf("\n\n<external_url_fetch url=%q platform=%q>\n%s\n</external_url_fetch>", u, firstStr(ex.Platform, "web"), body))
	}
	return sb.String()
}

func trimStepPreview(s string) string {
	clean := strings.TrimSpace(s)
	if clean == "" {
		return ""
	}
	runes := []rune(clean)
	if len(runes) > 360 {
		return string(runes[:360]) + "…"
	}
	return clean
}

func harnessToolTarget(tc harnessToolCall) string {
	switch tc.Tool {
	case "web_search", "search_files":
		return tc.Query
	case "fetch_url", "download_file":
		return tc.URL
	case "list_files":
		return firstStr(tc.Path, ".")
	case "read_file", "write_file", "edit_file":
		return tc.Path
	case "run_command":
		return tc.Command
	case "mcp_call":
		return tc.Server + "/" + tc.Name
	case "configure_mcp":
		return "configure_mcp/" + firstStr(tc.ID, tc.Action, "list")
	case "read_hmark_project", "import_hmark_images":
		return firstStr(tc.ProjectPath, "active-hmark-project")
	default:
		return tc.Tool
	}
}

func (s *Server) emitArticleAIStep(tracker *harnessResearchTracker, phase string, step harnessResearchStep, hop int) {
	if s == nil || s.events == nil || tracker == nil || strings.TrimSpace(tracker.TraceID) == "" {
		return
	}
	s.Emit("article_ai_step", map[string]any{
		"traceId":   tracker.TraceID,
		"phase":     phase, // "thinking" | "tool_start" | "tool_done"
		"hop":       hop,
		"tool":      step.Tool,
		"target":    step.Target,
		"ok":        step.OK,
		"note":      step.Note,
		"elapsedMs": step.ElapsedMs,
		"preview":   step.Preview,
		"diff":      step.Diff,
	})
}

func accumulateHopUsage(tracker *harnessResearchTracker, chatRes map[string]any, sys string, msgs []providers.ChatMessage, rawReply string) {
	if tracker == nil {
		return
	}
	tracker.Usage.Hops++
	if rawUsage, ok := chatRes["usage"]; ok && rawUsage != nil {
		switch u := rawUsage.(type) {
		case *providers.TokenUsage:
			if u != nil && (u.TotalTokens > 0 || u.InputTokens > 0 || u.OutputTokens > 0) {
				tracker.Usage.InputTokens += u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens
				tracker.Usage.OutputTokens += u.OutputTokens
				tracker.Usage.CacheReadTokens += u.CacheReadTokens
				tracker.Usage.TotalTokens += u.TotalTokens
				return
			}
		case map[string]any:
			if parsed := providers.ExtractTokenUsage(u); parsed != nil {
				tracker.Usage.InputTokens += parsed.InputTokens + parsed.CacheReadTokens + parsed.CacheWriteTokens
				tracker.Usage.OutputTokens += parsed.OutputTokens
				tracker.Usage.CacheReadTokens += parsed.CacheReadTokens
				tracker.Usage.TotalTokens += parsed.TotalTokens
				return
			}
		}
	}
	inEst := estimateMessagesTokens(sys, msgs)
	outEst := estimateTextTokens(rawReply)
	tracker.Usage.InputTokens += inEst
	tracker.Usage.OutputTokens += outEst
	tracker.Usage.TotalTokens += inEst + outEst
	tracker.Usage.Estimated = true
}

func (s *Server) executeSingleHarnessTool(ctx context.Context, tc harnessToolCall, tracker *harnessResearchTracker, hop int) string {
	start := time.Now()
	target := harnessToolTarget(tc)
	stepTool := tc.Tool
	if stepTool == "configure_mcp" {
		stepTool = "mcp_call"
	}
	s.emitArticleAIStep(tracker, "tool_start", harnessResearchStep{
		Tool:   stepTool,
		Target: target,
	}, hop)

	vaultDir, tm := "", ""
	if tracker != nil {
		vaultDir = tracker.VaultDir
		tm = tracker.ToolMode
	}

	step := harnessResearchStep{
		Tool:   stepTool,
		Target: target,
	}
	var resultText string

	switch tc.Tool {
	case "web_search":
		out, cnt, sErr := s.searchExternalWeb(ctx, tc.Query)
		step.OK = sErr == nil
		step.Note = fmt.Sprintf("%d 条结果", cnt)
		if sErr != nil {
			step.Note = sErr.Error()
			resultText = fmt.Sprintf("web_search(%q) 失败：%s", tc.Query, sErr.Error())
		} else {
			step.Preview = trimStepPreview(out)
			resultText = fmt.Sprintf("web_search(%q) 结果：\n%s", tc.Query, out)
		}

	case "fetch_url":
		out, ex, fErr := s.fetchExternalURLContext(ctx, tc.URL)
		step.OK = fErr == nil
		if ex != nil {
			step.Platform = ex.Platform
			step.Title = ex.Title
		}
		if fErr != nil {
			step.Note = fErr.Error()
			resultText = fmt.Sprintf("fetch_url(%q) 失败：%s", tc.URL, fErr.Error())
		} else {
			step.Preview = trimStepPreview(out)
			resultText = fmt.Sprintf("fetch_url(%q) 成功：\n%s", tc.URL, out)
		}

	case "download_file":
		dl, dErr := s.downloadExternalFileToVault(ctx, vaultDir, tc.URL, tc.SaveAs)
		step.SavedAs = dl.Path
		step.OK = dErr == nil
		if dErr != nil {
			step.Note = dErr.Error()
			resultText = fmt.Sprintf("download_file(%q) 失败：%s", tc.URL, dErr.Error())
		} else {
			step.Note = fmt.Sprintf("%d 字节", dl.Bytes)
			step.Preview = dl.Path
			if tracker != nil {
				tracker.DownloadedFiles = append(tracker.DownloadedFiles, harnessDownloadedFile{
					URL: tc.URL, Path: dl.Path, Bytes: dl.Bytes, ContentType: dl.ContentType,
				})
				tracker.VaultModified = true
			}
			resultText = fmt.Sprintf("download_file(%q) 已保存到文章库：%s（%d 字节，可直接在正文用 ![描述](%s) 引用）", tc.URL, dl.Path, dl.Bytes, dl.Path)
		}

	case "list_files":
		out, cnt, lErr := s.localToolListFiles(vaultDir, tc.Path, tc.MaxDepth)
		step.OK = lErr == nil
		step.Note = fmt.Sprintf("%d 项", cnt)
		if lErr != nil {
			step.Note = lErr.Error()
			resultText = fmt.Sprintf("list_files(%q) 失败：%s", target, lErr.Error())
		} else {
			step.Preview = trimStepPreview(out)
			resultText = fmt.Sprintf("list_files(%q) 结果：\n%s", target, out)
		}

	case "read_file":
		out, lineCnt, rErr := s.localToolReadFile(vaultDir, tc.Path, tc.StartLine, tc.EndLine)
		step.OK = rErr == nil
		step.Note = fmt.Sprintf("%d 行", lineCnt)
		if rErr != nil {
			step.Note = rErr.Error()
			resultText = fmt.Sprintf("read_file(%q) 失败：%s", tc.Path, rErr.Error())
		} else {
			step.Preview = trimStepPreview(out)
			resultText = fmt.Sprintf("read_file(%q) 内容：\n%s", tc.Path, out)
		}

	case "search_files":
		out, hitCnt, sErr := s.localToolSearchFiles(vaultDir, tc.Query, tc.Path)
		step.OK = sErr == nil
		step.Note = fmt.Sprintf("%d 处匹配", hitCnt)
		if sErr != nil {
			step.Note = sErr.Error()
			resultText = fmt.Sprintf("search_files(%q) 失败：%s", tc.Query, sErr.Error())
		} else {
			step.Preview = trimStepPreview(out)
			resultText = fmt.Sprintf("search_files(%q) 结果：\n%s", tc.Query, out)
		}

	case "read_hmark_project":
		out, resolvedDir, cnt, hErr := s.harnessToolReadHmarkProject(ctx, tc.ProjectPath)
		step.Target = firstStr(resolvedDir, target)
		step.OK = hErr == nil
		if hErr != nil {
			step.Note = hErr.Error()
			resultText = fmt.Sprintf("read_hmark_project 失败：%s", hErr.Error())
		} else {
			step.Note = fmt.Sprintf("%d 张画板", cnt)
			step.Preview = trimStepPreview(out)
			resultText = fmt.Sprintf("read_hmark_project 结果：\n%s", out)
		}

	case "import_hmark_images":
		if tm != "workspace-write" && tm != "full-access" {
			msg := "当前处于「只读」权限模式，无法将图片写入文章素材目录；请告知用户在右侧 AI 助手顶部切换到「文章库可写」或「本地命令」后再试"
			step.OK = false
			step.Note = "权限不足（只读模式）"
			resultText = "import_hmark_images 被拒绝：" + msg
		} else {
			out, cnt, iErr := s.harnessToolImportHmarkImages(ctx, tracker, tc.ProjectPath, tc.ItemIDs, tc.Variant)
			step.OK = iErr == nil
			if iErr != nil {
				step.Note = iErr.Error()
				resultText = fmt.Sprintf("import_hmark_images 失败：%s", iErr.Error())
			} else {
				step.Note = fmt.Sprintf("导入 %d 张图", cnt)
				step.Preview = trimStepPreview(out)
				resultText = out
			}
		}

	case "write_file":
		if tm != "workspace-write" && tm != "full-access" {
			msg := "当前处于「只读」权限模式，无法写入文件；请告知用户在右侧 AI 助手顶部切换到「文章库可写」或「本地命令」后再试"
			step.OK = false
			step.Note = "权限不足（只读模式）"
			resultText = fmt.Sprintf("write_file(%q) 被拒绝：%s", tc.Path, msg)
		} else {
			diffPreview, sum := previewMutatingToolDiff(vaultDir, tc)
			approved, denyReason := s.requestToolApproval(ctx, tracker, tc, target, diffPreview, sum)
			if !approved {
				step.OK = false
				step.Note = denyReason
				step.Diff = diffPreview
				resultText = fmt.Sprintf("write_file(%q) 未执行：%s。请尊重用户选择，说明情况或询问下一步。", tc.Path, denyReason)
			} else {
				relSaved, nBytes, wErr := s.localToolWriteFile(vaultDir, tc.Path, tc.Content, tc.Append)
				step.SavedAs = relSaved
				step.OK = wErr == nil
				step.Note = fmt.Sprintf("%d 字节", nBytes)
				if wErr != nil {
					step.Note = wErr.Error()
					resultText = fmt.Sprintf("write_file(%q) 失败：%s", tc.Path, wErr.Error())
				} else {
					step.Preview = relSaved
					step.Diff = diffPreview
					if tracker != nil {
						tracker.VaultModified = true
					}
					resultText = fmt.Sprintf("write_file(%q) 成功写入 %d 字节（相对路径：%s）", tc.Path, nBytes, relSaved)
				}
			}
		}

	case "edit_file":
		if tm != "workspace-write" && tm != "full-access" {
			msg := "当前处于「只读」权限模式，无法修改文件；请告知用户在右侧 AI 助手顶部切换到「文章库可写」或「本地命令」后再试"
			step.OK = false
			step.Note = "权限不足（只读模式）"
			resultText = fmt.Sprintf("edit_file(%q) 被拒绝：%s", tc.Path, msg)
		} else {
			diffPreview, sum := previewMutatingToolDiff(vaultDir, tc)
			approved, denyReason := s.requestToolApproval(ctx, tracker, tc, target, diffPreview, sum)
			if !approved {
				step.OK = false
				step.Note = denyReason
				step.Diff = diffPreview
				resultText = fmt.Sprintf("edit_file(%q) 未执行：%s。请尊重用户选择，说明情况或询问下一步。", tc.Path, denyReason)
			} else {
				relSaved, cnt, eErr := s.localToolEditFile(vaultDir, tc.Path, tc.OldText, tc.NewText, tc.ReplaceAll)
				step.SavedAs = relSaved
				step.OK = eErr == nil
				step.Note = fmt.Sprintf("替换 %d 处", cnt)
				if eErr != nil {
					step.Note = eErr.Error()
					resultText = fmt.Sprintf("edit_file(%q) 失败：%s", tc.Path, eErr.Error())
				} else {
					step.Preview = fmt.Sprintf("%s（替换 %d 处）", relSaved, cnt)
					step.Diff = diffPreview
					if tracker != nil {
						tracker.VaultModified = true
					}
					resultText = fmt.Sprintf("edit_file(%q) 成功替换 %d 处", relSaved, cnt)
				}
			}
		}

	case "run_command":
		if tm != "full-access" {
			msg := "当前未开启「本地命令」权限，无法执行 run_command；请告知用户在右侧 AI 助手顶部切换到「⚡ 本地命令」后再试"
			step.OK = false
			step.Note = "未开启本地命令权限"
			resultText = fmt.Sprintf("run_command(%q) 被拒绝：%s", tc.Command, msg)
		} else if dangerReason, blocked := checkDangerousCommand(tc.Command); blocked {
			msg := fmt.Sprintf("安全护栏拦截了高危命令（%s）；如需执行请由用户在系统终端手工确认操作", dangerReason)
			step.OK = false
			step.Note = "安全拦截"
			resultText = fmt.Sprintf("run_command(%q) 失败：%s", tc.Command, msg)
		} else {
			_, sum := previewMutatingToolDiff(vaultDir, tc)
			approved, denyReason := s.requestToolApproval(ctx, tracker, tc, target, "", sum)
			if !approved {
				step.OK = false
				step.Note = denyReason
				resultText = fmt.Sprintf("run_command(%q) 未执行：%s。请尊重用户选择，不要擅自绕过或重复执行该命令。", tc.Command, denyReason)
			} else {
				out, exitCode, cErr := s.localToolRunCommand(ctx, vaultDir, tc.Command, tc.TimeoutSec)
				step.OK = cErr == nil
				step.Note = fmt.Sprintf("exit %d", exitCode)
				step.Preview = trimStepPreview(out)
				if cErr != nil {
					step.Note = cErr.Error()
					resultText = fmt.Sprintf("run_command(%q) 失败（%s）：\n%s", tc.Command, cErr.Error(), out)
				} else {
					if tracker != nil {
						tracker.VaultModified = true
					}
					resultText = fmt.Sprintf("run_command(%q) 执行成功：\n%s", tc.Command, out)
				}
			}
		}

	case "mcp_call":
		mRes, mErr := s.callConfiguredMCPTool(ctx, tc.Server, tc.Name, tc.Arguments)
		step.OK = mErr == nil && !mRes.IsError
		step.Note = fmt.Sprintf("%dms", mRes.ElapsedMs)
		step.Preview = trimStepPreview(mRes.Text)
		if mErr != nil {
			step.Note = mErr.Error()
			resultText = fmt.Sprintf("mcp:%s 失败：%s", target, mErr.Error())
		} else if mRes.IsError {
			step.Note = "MCP 返回错误"
			resultText = fmt.Sprintf("mcp:%s 返回错误：\n%s", target, mRes.Text)
		} else {
			resultText = fmt.Sprintf("mcp:%s 执行成功：\n%s", target, mRes.Text)
		}

	case "configure_mcp":
		actLow := strings.ToLower(strings.TrimSpace(tc.Action))
		needApprove := actLow != "list"
		approved, denyReason := true, ""
		if needApprove {
			_, sum := previewMutatingToolDiff(vaultDir, tc)
			approved, denyReason = s.requestToolApproval(ctx, tracker, tc, target, "", sum)
		}
		if !approved {
			step.OK = false
			step.Note = denyReason
			resultText = fmt.Sprintf("configure_mcp 未执行：%s", denyReason)
		} else {
			out, ok, cfgErr := s.harnessConfigureMCP(ctx, tc, tm)
			step.OK = ok && cfgErr == nil
			step.Note = firstStr(tc.Action, "upsert")
			step.Preview = trimStepPreview(out)
			if cfgErr != nil {
				step.Note = cfgErr.Error()
				resultText = fmt.Sprintf("configure_mcp 失败：%s", cfgErr.Error())
			} else {
				resultText = fmt.Sprintf("configure_mcp 执行结果：\n%s", out)
			}
		}
	}

	step.ElapsedMs = time.Since(start).Milliseconds()
	if tracker != nil {
		tracker.Steps = append(tracker.Steps, step)
	}
	s.emitArticleAIStep(tracker, "tool_done", step, hop)
	return resultText
}

func hasLeakedToolProtocol(raw string) bool {
	if strings.TrimSpace(raw) == "" {
		return false
	}
	return reDSMLBlock.MatchString(raw) || reDSMLTagLine.MatchString(raw) || reToolCallXML.MatchString(raw)
}

func stripLeakedToolProtocol(raw string) string {
	out := reDSMLBlock.ReplaceAllString(raw, "")
	out = reDSMLTagLine.ReplaceAllString(out, "")
	out = reToolCallXML.ReplaceAllString(out, "")
	return strings.TrimSpace(out)
}

func (s *Server) finalizeHarnessReply(
	ctx context.Context,
	req hostChatRequest,
	msgs []providers.ChatMessage,
	chatRes map[string]any,
	tracker *harnessResearchTracker,
	hop int,
	mcpAliases map[string]mcpToolAlias,
) (map[string]any, error) {
	rawReply, _ := chatRes["text"].(string)
	leaked := hasLeakedToolProtocol(rawReply) || len(parseHarnessToolCallsWithAliases(rawReply, mcpAliases)) > 0
	if !leaked {
		return chatRes, nil
	}
	cleaned := stripLeakedToolProtocol(rawReply)
	if len([]rune(cleaned)) >= 24 && len(parseHarnessToolCallsWithAliases(cleaned, mcpAliases)) == 0 {
		chatRes["text"] = cleaned
		chatRes["content"] = cleaned
		return chatRes, nil
	}

	// The model emitted ONLY raw tool markup on the final hop (e.g. < | | DSML | | calls>).
	// Perform one strict no-tools synthesis pass so raw protocol markup never reaches the user (#443).
	if s.events != nil && tracker != nil && strings.TrimSpace(tracker.TraceID) != "" {
		s.Emit("article_ai_delta", map[string]any{
			"traceId": tracker.TraceID,
			"hop":     hop + 1,
			"reset":   true,
		})
	}
	s.emitArticleAIStep(tracker, "thinking", harnessResearchStep{
		Tool: "thinking",
		Note: "汇总已获取资料，生成最终回复",
	}, hop+1)

	synthMsgs := append([]providers.ChatMessage(nil), msgs...)
	synthMsgs = append(synthMsgs, providers.ChatMessage{
		Role:    "user",
		Content: "【系统提示】调研与工具调用阶段已结束，当前禁止再调用任何工具（严禁输出 DSML、XML、function_calls 或工具调用 JSON）。请直接基于以上已获取的全部真实资料，按约定格式输出完整的最终回答。",
	})
	synthReq := req
	synthReq.Messages = synthMsgs
	synthReq.Tools = nil
	if !synthReq.JSONMode && s.events != nil && tracker != nil && strings.TrimSpace(tracker.TraceID) != "" {
		curTrace := tracker.TraceID
		synthReq.OnDelta = func(delta string) {
			if delta == "" {
				return
			}
			s.Emit("article_ai_delta", map[string]any{
				"traceId": curTrace,
				"hop":     hop + 1,
				"delta":   delta,
			})
		}
	}
	var (
		finalRes map[string]any
		err      error
	)
	if synthReq.JSONMode {
		finalRes, err = s.executeHostChatWithJSONFallback(ctx, synthReq)
	} else {
		finalRes, err = s.executeHostChat(ctx, synthReq)
	}
	if err != nil {
		return chatRes, nil
	}
	finalRaw, _ := finalRes["text"].(string)
	accumulateHopUsage(tracker, finalRes, synthReq.System, synthMsgs, finalRaw)
	finalClean := stripLeakedToolProtocol(finalRaw)
	if finalClean != "" {
		finalRes["text"] = finalClean
		finalRes["content"] = finalClean
	}
	return finalRes, nil
}

func (s *Server) executeHostChatWithResearchLoop(
	ctx context.Context,
	req hostChatRequest,
	tracker *harnessResearchTracker,
) (map[string]any, error) {
	msgs := append([]providers.ChatMessage(nil), req.Messages...)
	tm := req.ToolMode
	if tracker != nil && tracker.ToolMode != "" {
		tm = tracker.ToolMode
	}
	toolDefs, mcpAliases := s.buildArticleHarnessToolDefs(ctx, tm)

	streamedAny := false
	for hop := 0; hop <= maxHarnessToolHops; hop++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var pruned int
		msgs, pruned = compactToolLoopMessages(msgs, defaultToolLoopRuneBudget)
		if pruned > 0 && tracker != nil {
			tracker.Usage.PrunedToolOutputs += pruned
		}
		if streamedAny && s.events != nil && tracker != nil && strings.TrimSpace(tracker.TraceID) != "" {
			s.Emit("article_ai_delta", map[string]any{
				"traceId": tracker.TraceID,
				"hop":     hop,
				"reset":   true,
			})
			streamedAny = false
		}
		s.emitArticleAIStep(tracker, "thinking", harnessResearchStep{
			Tool: "thinking",
			Note: fmt.Sprintf("第 %d 轮推理", hop+1),
		}, hop)

		curReq := req
		curReq.Messages = msgs
		if len(toolDefs) > 0 && hop < maxHarnessToolHops {
			curReq.Tools = toolDefs
		} else if hop == maxHarnessToolHops && hop > 0 {
			// Explicitly inform the model on the final hop that tool calling is closed so
			// it synthesizes a clean user-facing answer instead of leaking raw DSML/tool tags (#443).
			curReq.Tools = nil
			curReq.Messages = append(append([]providers.ChatMessage(nil), msgs...), providers.ChatMessage{
				Role:    "user",
				Content: "【系统提示】工具调用轮次已达上限，当前禁止继续调用任何工具（不要输出 DSML、XML 或工具调用 JSON）。请直接基于上面已经获取的全部真实信息，输出完整的最终回答。",
			})
		}
		if !curReq.JSONMode && s.events != nil && tracker != nil && strings.TrimSpace(tracker.TraceID) != "" {
			curHop := hop
			curTrace := tracker.TraceID
			curReq.OnDelta = func(delta string) {
				if delta == "" {
					return
				}
				streamedAny = true
				s.Emit("article_ai_delta", map[string]any{
					"traceId": curTrace,
					"hop":     curHop,
					"delta":   delta,
				})
			}
		}
		var (
			chatRes map[string]any
			err     error
		)
		if curReq.JSONMode {
			chatRes, err = s.executeHostChatWithJSONFallback(ctx, curReq)
		} else {
			chatRes, err = s.executeHostChat(ctx, curReq)
		}
		if err != nil {
			return nil, err
		}
		rawReply, _ := chatRes["text"].(string)
		accumulateHopUsage(tracker, chatRes, curReq.System, msgs, rawReply)

		// Path 1: Native OpenAI function calling (tool_calls) (#437)
		if nativeCalls, ok := chatRes["toolCalls"].([]providers.ToolCall); ok && len(nativeCalls) > 0 && hop < maxHarnessToolHops {
			msgs = append(msgs, providers.ChatMessage{
				Role:      "assistant",
				Content:   rawReply,
				ToolCalls: nativeCalls,
			})
			for i, ntc := range nativeCalls {
				if i >= maxHarnessToolsPerHop {
					msgs = append(msgs, providers.ChatMessage{
						Role:       "tool",
						ToolCallID: ntc.ID,
						Name:       ntc.Function.Name,
						Content:    "已达到单轮工具并发上限，请在下一轮继续调用",
					})
					continue
				}
				tc, valid := convertNativeToolCall(ntc, mcpAliases)
				if !valid {
					msgs = append(msgs, providers.ChatMessage{
						Role:       "tool",
						ToolCallID: ntc.ID,
						Name:       ntc.Function.Name,
						Content:    fmt.Sprintf("未知工具：%s", ntc.Function.Name),
					})
					continue
				}
				resOut := s.executeSingleHarnessTool(ctx, tc, tracker, hop)
				// Refresh MCP tool definitions immediately if configure_mcp added/changed a server!
				if tc.Tool == "configure_mcp" {
					toolDefs, mcpAliases = s.buildArticleHarnessToolDefs(ctx, tm)
				}
				msgs = append(msgs, providers.ChatMessage{
					Role:       "tool",
					ToolCallID: ntc.ID,
					Name:       ntc.Function.Name,
					Content:    resOut,
				})
			}
			continue
		}

		// Path 2: Fallback text JSON / DeepSeek DSML / <tool_call> XML tool calls
		calls := parseHarnessToolCallsWithAliases(rawReply, mcpAliases)
		if len(calls) == 0 || hop == maxHarnessToolHops {
			return s.finalizeHarnessReply(ctx, req, msgs, chatRes, tracker, hop, mcpAliases)
		}

		var resBuf strings.Builder
		resBuf.WriteString("【工具执行结果】\n请结合以下真实返回结果继续完成任务；若仍需补充调用工具可继续，否则请直接输出最终约定格式的结果。")
		for idx, tc := range calls {
			resOut := s.executeSingleHarnessTool(ctx, tc, tracker, hop)
			if tc.Tool == "configure_mcp" {
				toolDefs, mcpAliases = s.buildArticleHarnessToolDefs(ctx, tm)
			}
			resBuf.WriteString(fmt.Sprintf("\n\n[%d] %s", idx+1, resOut))
		}

		msgs = append(msgs,
			providers.ChatMessage{Role: "assistant", Content: rawReply},
			providers.ChatMessage{Role: "user", Content: resBuf.String()},
		)
	}
	return nil, bad("工具调用轮次超出上限")
}
