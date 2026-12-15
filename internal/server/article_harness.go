package server

import (
	"bytes"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/skills"
)

const (
	maxWorkspaceRulesTotalRunes = 16000
	maxWorkspaceRuleFileBytes   = 64 << 10 // 64 KiB per rule file
	maxContextRefItems          = 8
	maxContextFileRunes         = 4000
	maxContextDirFiles          = 4
	maxContextDirFileRunes      = 1200
	maxContextTotalRunes        = 12000
)

type workspaceRuleFile struct {
	Path    string `json:"path"`    // vault-relative forward-slash path, e.g. "AGENTS.md" or "公众号/AGENTS.md"
	Scope   string `json:"scope"`   // "root" | "dir"
	Chars   int    `json:"chars"`   // rune count loaded into prompt
	ModTime int64  `json:"modTime"` // unix ms
	Preview string `json:"preview,omitempty"`
	Content string `json:"-"`
}

type vaultLocalSkill struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Path        string `json:"path"` // vault-relative path to SKILL.md
	Body        string `json:"-"`
}

type workspaceContextRef struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"` // "file" | "dir"
	Chars   int    `json:"chars"`
	Content string `json:"-"`
}

type articleWorkspaceRulesResult struct {
	VaultDir      string              `json:"vaultDir"`
	Rules         []workspaceRuleFile `json:"rules"`
	TotalChars    int                 `json:"totalChars"`
	HasRootAgents bool                `json:"hasRootAgents"`
	LocalSkills   []vaultLocalSkill   `json:"localSkills"`
	Dirs          []string            `json:"dirs"`
}

func isWorkspaceRuleFilename(name string) bool {
	low := strings.ToLower(strings.TrimSpace(filepath.Base(name)))
	return low == "agents.md" || low == "agents.override.md" || low == "claude.md"
}

// discoverArticleWorkspaceRules scans the active vault root and ancestor directories of
// activeFileRel for AGENTS.md / AGENTS.override.md (falling back to CLAUDE.md at root)
// plus vault-local project skills under .agents/skills and .handraw/skills (#420).
func discoverArticleWorkspaceRules(vaultDir, activeFileRel string) articleWorkspaceRulesResult {
	res := articleWorkspaceRulesResult{
		VaultDir:    vaultDir,
		Rules:       []workspaceRuleFile{},
		LocalSkills: []vaultLocalSkill{},
		Dirs:        []string{},
	}
	if strings.TrimSpace(vaultDir) == "" || !statIsDir(vaultDir) {
		return res
	}
	rootAbs, err := filepath.Abs(vaultDir)
	if err != nil {
		return res
	}
	res.VaultDir = rootAbs
	res.Dirs = listVaultTopDirs(rootAbs)
	res.LocalSkills = discoverVaultLocalSkills(rootAbs)

	// Build directory chain strictly inside rootAbs: ["", "sub", "sub/child", ...]
	dirChain := []string{""}
	cleanRel := strings.Trim(strings.ReplaceAll(strings.TrimSpace(activeFileRel), "\\", "/"), "/")
	if cleanRel != "" && !strings.Contains(cleanRel, ":") {
		parts := strings.Split(cleanRel, "/")
		// Drop filename segment if the last segment looks like a file (or if it's an existing file).
		if len(parts) > 0 {
			parentParts := parts
			last := parts[len(parts)-1]
			if strings.Contains(last, ".") {
				parentParts = parts[:len(parts)-1]
			}
			cur := ""
			for _, seg := range parentParts {
				if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
					break
				}
				if cur == "" {
					cur = seg
				} else {
					cur = cur + "/" + seg
				}
				candidateAbs := filepath.Join(rootAbs, filepath.FromSlash(cur))
				if relCheck, rErr := filepath.Rel(rootAbs, candidateAbs); rErr != nil || strings.HasPrefix(relCheck, "..") {
					break
				}
				if statIsDir(candidateAbs) {
					dirChain = append(dirChain, cur)
				}
			}
		}
	}

	remaining := maxWorkspaceRulesTotalRunes
	seenPaths := map[string]bool{}

	tryLoadRule := func(dirRel, filename, scope string) bool {
		if remaining <= 0 {
			return false
		}
		dirAbs := rootAbs
		if dirRel != "" {
			dirAbs = filepath.Join(rootAbs, filepath.FromSlash(dirRel))
		}
		fullPath := filepath.Join(dirAbs, filename)
		info, stErr := os.Stat(fullPath)
		if stErr != nil || info.IsDir() {
			return false
		}
		// Symlink guard: rule file must resolve inside rootAbs.
		if realRoot, err1 := filepath.EvalSymlinks(rootAbs); err1 == nil {
			if realFile, err2 := filepath.EvalSymlinks(fullPath); err2 == nil {
				if relReal, err3 := filepath.Rel(realRoot, realFile); err3 != nil || strings.HasPrefix(relReal, "..") {
					return false
				}
			}
		}
		relPath := filename
		if dirRel != "" {
			relPath = dirRel + "/" + filename
		}
		key := strings.ToLower(relPath)
		if seenPaths[key] {
			return true
		}
		if info.Size() > maxWorkspaceRuleFileBytes {
			// Still read first 64 KiB cleanly.
		}
		raw, rErr := os.ReadFile(fullPath)
		if rErr != nil {
			return false
		}
		if len(raw) > maxWorkspaceRuleFileBytes {
			raw = raw[:maxWorkspaceRuleFileBytes]
		}
		text := strings.TrimSpace(strings.ReplaceAll(string(raw), "\r\n", "\n"))
		if text == "" {
			return false
		}
		runes := []rune(text)
		if len(runes) > remaining {
			text = string(runes[:remaining]) + "\n…（规则已按上下文预算截断）"
			runes = []rune(text)
		}
		remaining -= len(runes)
		seenPaths[key] = true
		preview := strings.ReplaceAll(text, "\n", " ")
		if pr := []rune(preview); len(pr) > 120 {
			preview = string(pr[:120]) + "…"
		}
		res.Rules = append(res.Rules, workspaceRuleFile{
			Path:    relPath,
			Scope:   scope,
			Chars:   len(runes),
			ModTime: info.ModTime().UnixMilli(),
			Preview: preview,
			Content: text,
		})
		res.TotalChars += len(runes)
		return true
	}

	for idx, dirRel := range dirChain {
		scope := "dir"
		if idx == 0 {
			scope = "root"
		}
		hasAgents := tryLoadRule(dirRel, "AGENTS.md", scope)
		hasOverride := tryLoadRule(dirRel, "AGENTS.override.md", scope)
		if idx == 0 {
			if hasAgents {
				res.HasRootAgents = true
			}
			if !hasAgents && !hasOverride {
				_ = tryLoadRule(dirRel, "CLAUDE.md", scope)
			}
		}
	}

	return res
}

func listVaultTopDirs(rootAbs string) []string {
	entries, err := os.ReadDir(rootAbs)
	if err != nil {
		return []string{}
	}
	out := make([]string, 0, 12)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if name == "" || strings.HasPrefix(name, ".") {
			continue
		}
		low := strings.ToLower(name)
		if low == "assets" || low == "node_modules" || low == "vendor" || low == "__pycache__" {
			continue
		}
		out = append(out, name)
		if len(out) >= 24 {
			break
		}
	}
	sort.Strings(out)
	return out
}

func discoverVaultLocalSkills(rootAbs string) []vaultLocalSkill {
	roots := []string{
		filepath.Join(rootAbs, ".agents", "skills"),
		filepath.Join(rootAbs, ".handraw", "skills"),
	}
	out := []vaultLocalSkill{}
	seen := map[string]bool{}
	for _, base := range roots {
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			skillPath := filepath.Join(base, e.Name(), "SKILL.md")
			info, stErr := os.Stat(skillPath)
			if stErr != nil || info.IsDir() || info.Size() > maxWorkspaceRuleFileBytes {
				continue
			}
			raw, rErr := os.ReadFile(skillPath)
			if rErr != nil {
				continue
			}
			id := skills.SanitizeID(e.Name())
			if id == "" || seen[id] {
				continue
			}
			name, desc, body := parseSimpleSkillFrontmatter(string(raw), e.Name())
			if strings.TrimSpace(body) == "" {
				continue
			}
			seen[id] = true
			relPath := filepath.ToSlash(strings.TrimPrefix(strings.TrimPrefix(skillPath, rootAbs), string(os.PathSeparator)))
			out = append(out, vaultLocalSkill{
				ID:          id,
				Name:        name,
				Description: desc,
				Path:        relPath,
				Body:        body,
			})
			if len(out) >= 24 {
				return out
			}
		}
	}
	return out
}

func parseSimpleSkillFrontmatter(raw, fallbackName string) (name, desc, body string) {
	text := strings.ReplaceAll(raw, "\r\n", "\n")
	name = strings.TrimSpace(fallbackName)
	body = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "---\n") {
		return name, "", body
	}
	rest := text[4:]
	endIdx := strings.Index(rest, "\n---")
	if endIdx < 0 {
		return name, "", body
	}
	fm := rest[:endIdx]
	body = strings.TrimSpace(rest[endIdx+4:])
	for _, ln := range strings.Split(fm, "\n") {
		k, v, ok := strings.Cut(ln, ":")
		if !ok {
			continue
		}
		val := strings.Trim(strings.TrimSpace(v), `"'`)
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "name":
			if val != "" {
				name = val
			}
		case "description":
			desc = val
		}
	}
	return name, desc, body
}

func buildWorkspaceRulesPromptBlock(rules []workspaceRuleFile) string {
	if len(rules) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("请优先遵循当前文章库（项目目录）自动加载的写作与归档规则（越靠近当前文件的子目录规则优先级越高）：")
	for _, r := range rules {
		sb.WriteString("\n\n<workspace_rules path=\"")
		sb.WriteString(r.Path)
		sb.WriteString("\" scope=\"")
		sb.WriteString(r.Scope)
		sb.WriteString("\">\n")
		sb.WriteString(r.Content)
		sb.WriteString("\n</workspace_rules>")
	}
	return sb.String()
}

func resolveArticleContextRefs(vaultDir string, rawPaths []string) []workspaceContextRef {
	if strings.TrimSpace(vaultDir) == "" || len(rawPaths) == 0 {
		return nil
	}
	out := make([]workspaceContextRef, 0, len(rawPaths))
	seen := map[string]bool{}
	remaining := maxContextTotalRunes

	for _, raw := range rawPaths {
		if len(out) >= maxContextRefItems || remaining <= 0 {
			break
		}
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		absPath, normRel, err := resolveVaultRelPathWithOpts(vaultDir, p, false, true)
		if err != nil {
			continue
		}
		key := strings.ToLower(normRel)
		if seen[key] {
			continue
		}
		info, stErr := os.Stat(absPath)
		if stErr != nil {
			continue
		}
		seen[key] = true

		if !info.IsDir() {
			fKind, _ := classifyVaultFileKind(normRel)
			humanSize := func(sz int64) string {
				switch {
				case sz >= 1<<20:
					return fmt.Sprintf("%.1f MB", float64(sz)/(1<<20))
				case sz >= 1<<10:
					return fmt.Sprintf("%.1f KB", float64(sz)/(1<<10))
				default:
					return fmt.Sprintf("%d B", sz)
				}
			}
			if fKind == "image" || fKind == "video" || fKind == "audio" || fKind == "pdf" {
				base := path.Base(normRel)
				var meta string
				switch fKind {
				case "image":
					meta = fmt.Sprintf("[本地图片文件] 路径：%s（大小：%s）。如需在正文中引用或插入此图片，请直接使用 Markdown：![%s](%s)", normRel, humanSize(info.Size()), strings.TrimSuffix(base, path.Ext(base)), normRel)
				case "video":
					meta = fmt.Sprintf("[本地视频文件] 路径：%s（大小：%s）。如需在正文中嵌入此视频，请使用：<video src=\"%s\" controls></video>", normRel, humanSize(info.Size()), normRel)
				case "audio":
					meta = fmt.Sprintf("[本地音频文件] 路径：%s（大小：%s）。如需在正文中嵌入此音频，请使用：<audio src=\"%s\" controls></audio>", normRel, humanSize(info.Size()), normRel)
				case "pdf":
					meta = fmt.Sprintf("[本地 PDF 文档] 路径：%s（大小：%s）。如需在正文中引用，可使用链接：[%s](%s)", normRel, humanSize(info.Size()), base, normRel)
				}
				n := len([]rune(meta))
				remaining -= n
				out = append(out, workspaceContextRef{
					Path:    normRel,
					Kind:    fKind,
					Chars:   n,
					Content: meta,
				})
				continue
			}
			b, rErr := os.ReadFile(absPath)
			if rErr != nil {
				continue
			}
			if len(b) > vaultPreviewMaxBytes {
				b = b[:vaultPreviewMaxBytes]
			}
			sample := b
			if len(sample) > 512 {
				sample = sample[:512]
			}
			if bytes.IndexByte(sample, 0) >= 0 {
				meta := fmt.Sprintf("[本地二进制文件] 路径：%s（大小：%s）", normRel, humanSize(info.Size()))
				n := len([]rune(meta))
				remaining -= n
				out = append(out, workspaceContextRef{
					Path:    normRel,
					Kind:    "file",
					Chars:   n,
					Content: meta,
				})
				continue
			}
			txt := strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n"))
			if txt == "" {
				continue
			}
			capLen := maxContextFileRunes
			if capLen > remaining {
				capLen = remaining
			}
			if r := []rune(txt); len(r) > capLen {
				txt = string(r[:capLen]) + "\n…（参考内容已截断）"
			}
			n := len([]rune(txt))
			remaining -= n
			out = append(out, workspaceContextRef{
				Path:    normRel,
				Kind:    "file",
				Chars:   n,
				Content: txt,
			})
			continue
		}

		// Directory reference: collect up to maxContextDirFiles most recently modified Markdown files inside.
		type dirNote struct {
			rel     string
			abs     string
			modTime int64
		}
		notes := []dirNote{}
		entries, dErr := os.ReadDir(absPath)
		if dErr != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || strings.HasPrefix(e.Name(), ".") || !isMarkdownExt(e.Name()) {
				continue
			}
			fi, fiErr := e.Info()
			if fiErr != nil {
				continue
			}
			notes = append(notes, dirNote{
				rel:     normRel + "/" + e.Name(),
				abs:     filepath.Join(absPath, e.Name()),
				modTime: fi.ModTime().UnixMilli(),
			})
		}
		sort.Slice(notes, func(i, j int) bool { return notes[i].modTime > notes[j].modTime })
		if len(notes) > maxContextDirFiles {
			notes = notes[:maxContextDirFiles]
		}
		var sb strings.Builder
		sb.WriteString("目录 " + normRel + "/ 中的近期笔记：\n")
		for _, nt := range notes {
			if remaining <= 200 {
				break
			}
			b, rErr := os.ReadFile(nt.abs)
			if rErr != nil {
				continue
			}
			txt := strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n"))
			if txt == "" {
				continue
			}
			capLen := maxContextDirFileRunes
			if capLen > remaining {
				capLen = remaining
			}
			if r := []rune(txt); len(r) > capLen {
				txt = string(r[:capLen]) + "…"
			}
			sb.WriteString("\n--- " + nt.rel + " ---\n")
			sb.WriteString(txt)
			sb.WriteString("\n")
			remaining -= len([]rune(txt))
		}
		body := strings.TrimSpace(sb.String())
		if body == "" {
			continue
		}
		out = append(out, workspaceContextRef{
			Path:    normRel + "/",
			Kind:    "dir",
			Chars:   len([]rune(body)),
			Content: body,
		})
	}
	return out
}

func appendContextRefsToUserMsg(sb *strings.Builder, refs []workspaceContextRef) {
	if len(refs) == 0 {
		return
	}
	sb.WriteString("\n\n【用户通过 @ 引用的文章库参考上下文】")
	for _, ref := range refs {
		sb.WriteString("\n\n<referenced_context path=\"")
		sb.WriteString(ref.Path)
		sb.WriteString("\" kind=\"")
		sb.WriteString(ref.Kind)
		sb.WriteString("\">\n")
		sb.WriteString(ref.Content)
		sb.WriteString("\n</referenced_context>")
	}
}

func mergeGlobalAndLocalSkills(globalSkills []skills.Skill, localSkills []vaultLocalSkill) []skills.Skill {
	if len(localSkills) == 0 {
		return globalSkills
	}
	out := make([]skills.Skill, 0, len(globalSkills)+len(localSkills))
	seen := map[string]bool{}
	// Project-local skills take precedence on ID collision (standard harness precedence).
	for _, ls := range localSkills {
		id := skills.SanitizeID(ls.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, skills.Skill{
			ID:          id,
			Name:        ls.Name,
			Description: ls.Description,
			Body:        ls.Body,
			Content:     ls.Body,
			Enabled:     true,
		})
	}
	for _, gs := range globalSkills {
		id := skills.SanitizeID(gs.ID)
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, gs)
	}
	return out
}

// articleVaultRules returns currently active AGENTS.md rule layers, vault folders, and local skills (#420).
func (s *Server) articleVaultRules(w http.ResponseWriter, r *http.Request) (any, error) {
	vaultDir, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}
	activeRel := strings.TrimSpace(r.URL.Query().Get("path"))
	return discoverArticleWorkspaceRules(vaultDir, activeRel), nil
}

// articleVaultInitAgents implements `/init`: samples directory structure & representative articles
// from the active vault to draft a tailored AGENTS.md for user review before saving (#420).
func (s *Server) articleVaultInitAgents(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Instruction  string `json:"instruction"`
		TextModelRef string `json:"textModelRef"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	vaultDir, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}

	type sampledNote struct {
		rel     string
		title   string
		excerpt string
		modTime int64
	}
	candidates := []sampledNote{}
	allPaths := []string{}

	var walk func(curAbs, curRel string, depth int)
	walk = func(curAbs, curRel string, depth int) {
		if depth > 4 || len(allPaths) >= 40 {
			return
		}
		entries, dErr := os.ReadDir(curAbs)
		if dErr != nil {
			return
		}
		for _, e := range entries {
			name := e.Name()
			if name == "" || strings.HasPrefix(name, ".") {
				continue
			}
			nextRel := name
			if curRel != "" {
				nextRel = curRel + "/" + name
			}
			nextAbs := filepath.Join(curAbs, name)
			if e.IsDir() {
				low := strings.ToLower(name)
				if low == "assets" || low == "node_modules" || low == "vendor" {
					continue
				}
				walk(nextAbs, nextRel, depth+1)
				continue
			}
			if !isMarkdownExt(name) || isWorkspaceRuleFilename(name) {
				continue
			}
			allPaths = append(allPaths, nextRel)
			fi, fiErr := e.Info()
			if fiErr != nil || fi.Size() < 80 || fi.Size() > vaultMaxBytes {
				continue
			}
			candidates = append(candidates, sampledNote{
				rel:     nextRel,
				modTime: fi.ModTime().UnixMilli(),
			})
		}
	}
	walk(vaultDir, "", 0)

	sort.Slice(candidates, func(i, j int) bool { return candidates[i].modTime > candidates[j].modTime })
	if len(candidates) > 4 {
		candidates = candidates[:4]
	}

	sampledFiles := make([]string, 0, len(candidates))
	var sampleBuf strings.Builder
	for i := range candidates {
		abs := filepath.Join(vaultDir, filepath.FromSlash(candidates[i].rel))
		b, rErr := os.ReadFile(abs)
		if rErr != nil {
			continue
		}
		txt := strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n"))
		if txt == "" {
			continue
		}
		candidates[i].title = extractMarkdownTitle(txt, abs)
		if r := []rune(txt); len(r) > 1200 {
			txt = string(r[:1200]) + "\n…"
		}
		sampledFiles = append(sampledFiles, candidates[i].rel)
		sampleBuf.WriteString("\n\n--- 代表作：")
		sampleBuf.WriteString(candidates[i].rel)
		sampleBuf.WriteString(" ---\n")
		sampleBuf.WriteString(txt)
	}

	topDirs := listVaultTopDirs(vaultDir)
	_, existingErr := os.Stat(filepath.Join(vaultDir, "AGENTS.md"))
	exists := existingErr == nil

	sysPrompt := strings.TrimSpace(`你是文章库 AI Harness 的规则设计师，负责像代码仓库的 /init 命令一样，为创作者的文章根目录生成一份简洁、实用、可直接被 AI 写作助手严格执行的 AGENTS.md。

要求：
1. 直接输出干净的 Markdown 文档（以 "# AGENTS.md" 或 "# 写作规范（AGENTS.md）" 开头），不要加解释前后缀，不要包裹外层代码块。
2. 篇幅精炼（建议 400~900 字），每条规则具体可执行，不要写空洞正确的废话。
3. 建议包含 6 个紧凑小节：
   - ## 定位与读者（从代表作或用户补充推断）
   - ## 文风与语言习惯（从代表作提炼真实句长节奏、常用转折与口语习惯，避免书面说教）
   - ## 结构与标题约定（开头直接进场景还是先抛问题、小标题层级、非鸡汤结尾习惯）
   - ## 目录与归档约定（贴合当前文章库已有的文件夹结构）
   - ## 外部资料检索与素材下载规范（引用公众号/X/网页时先抓取核实并保留出处；下载的外部图片/文件统一保存到 assets/downloads/ 并用相对路径引用，严禁虚构不存在的图片链接）
   - ## 红线与禁用 AI 腔（明确禁用“值得注意的是/总而言之/不仅而且/赋能/闭环”等 AI 套话与 PPT 加粗列表体，保留事实与配图链接）
4. 如果当前文章库尚无代表作，生成一份高质量中文创作者通用起始模板，并在需个性化处用简洁注释标注，方便用户随时改写。`)

	var userMsg strings.Builder
	userMsg.WriteString("【文章库名称】\n")
	userMsg.WriteString(filepath.Base(vaultDir))
	if len(topDirs) > 0 {
		userMsg.WriteString("\n\n【一级目录】\n")
		userMsg.WriteString(strings.Join(topDirs, "、"))
	}
	if len(allPaths) > 0 {
		userMsg.WriteString("\n\n【近期文章路径概览】\n")
		limit := len(allPaths)
		if limit > 20 {
			limit = 20
		}
		userMsg.WriteString(strings.Join(allPaths[:limit], "\n"))
	}
	if strings.TrimSpace(req.Instruction) != "" {
		userMsg.WriteString("\n\n【创作者额外要求】\n")
		userMsg.WriteString(strings.TrimSpace(req.Instruction))
	}
	if sampleBuf.Len() > 0 {
		userMsg.WriteString("\n\n【抽样代表作节选（请从中提炼真实文风与结构习惯）】")
		userMsg.WriteString(sampleBuf.String())
	} else {
		userMsg.WriteString("\n\n【说明】当前文章库暂无已有代表作，请生成一份简洁实用的创作者起始 AGENTS.md 模板。")
	}

	chatRes, err := s.executeHostChat(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(req.TextModelRef),
		Scene:      "articleEdit",
		Capability: "text",
		System:     sysPrompt,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userMsg.String()}},
		JSONMode:   false,
		MaxTokens:  4096,
		WorkDir:    vaultDir,
	})
	if err != nil {
		return nil, err
	}
	content := strings.TrimSpace(asString(chatRes["text"]))
	if content == "" {
		return nil, bad("AI 生成的 AGENTS.md 为空，请重试")
	}
	// Strip outer markdown fence if a model wrapped the document in ```markdown ... ```.
	if strings.HasPrefix(content, "```") {
		lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
		if len(lines) >= 3 && strings.HasPrefix(strings.TrimSpace(lines[len(lines)-1]), "```") {
			content = strings.TrimSpace(strings.Join(lines[1:len(lines)-1], "\n"))
		}
	}

	summary := "已生成起始 AGENTS.md 写作规则模板，确认后点击写入即可全库自动生效。"
	if len(sampledFiles) > 0 {
		summary = "已结合库内 " + strings.Join(sampledFiles, "、") + " 提炼写作规则，确认后点击写入即可全库自动生效。"
	}
	return attachChatMeta(map[string]any{
		"ok":            true,
		"mode":          "write",
		"path":          "AGENTS.md",
		"suggestedPath": "AGENTS.md",
		"title":         "AGENTS.md",
		"content":       content,
		"exists":        exists,
		"sampledFiles":  sampledFiles,
		"summary":       summary,
	}, chatRes), nil
}

// sanitizeSuggestedArticlePath cleans an LLM-proposed vault relative markdown path so it stays
// safely inside the active vault and always ends with .md.
func sanitizeSuggestedArticlePath(raw, fallbackTitle string) string {
	s := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	s = strings.Trim(s, "/\"'` ")
	if s == "" || strings.Contains(s, ":") || strings.Contains(s, "..") {
		return ""
	}
	parts := strings.Split(s, "/")
	cleanParts := make([]string, 0, len(parts))
	for _, seg := range parts {
		seg = strings.TrimSpace(seg)
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			continue
		}
		seg = strings.Map(func(r rune) rune {
			if strings.ContainsRune(`<>:"|?*`, r) {
				return '-'
			}
			return r
		}, seg)
		if seg != "" {
			cleanParts = append(cleanParts, seg)
		}
	}
	if len(cleanParts) == 0 {
		return ""
	}
	joined := strings.Join(cleanParts, "/")
	if !isMarkdownExt(joined) {
		joined += ".md"
	}
	return joined
}

var (
	reMDImageInline   = regexp.MustCompile(`!\[([^\]]*)\]\(([^)\r\n]+)\)`)
	reWikiEmbedInline = regexp.MustCompile(`!\[\[([^\[\]\r\n]+)\]\]`)
)

// sanitizeHallucinatedImages downgrades AI-invented Markdown/wikilink image references whose target
// neither exists in the active vault nor appears in the user's source/context into clean editorial
// illustration cues (`> 📷 建议配图：...`), preventing broken attachment placeholders (#422).
func sanitizeHallucinatedImages(md, vaultDir, activeFile, originalContent, instruction string, contextRefs []workspaceContextRef) string {
	out, _ := sanitizeHallucinatedImagesWithMeta(md, vaultDir, activeFile, "", originalContent, instruction, contextRefs, nil)
	return out
}

func relSlashBetweenDirs(fromDir, targetVaultRel string) string {
	t := strings.TrimLeft(path.Clean("/"+strings.ReplaceAll(targetVaultRel, "\\", "/")), "/")
	f := strings.Trim(strings.ReplaceAll(fromDir, "\\", "/"), "/")
	if f == "" || f == "." {
		return t
	}
	fParts := strings.Split(f, "/")
	tParts := strings.Split(t, "/")
	common := 0
	for common < len(fParts) && common < len(tParts)-1 && fParts[common] == tParts[common] {
		common++
	}
	up := len(fParts) - common
	out := make([]string, 0, up+len(tParts)-common)
	for i := 0; i < up; i++ {
		out = append(out, "..")
	}
	out = append(out, tParts[common:]...)
	return strings.Join(out, "/")
}

// sanitizeHallucinatedImagesWithMeta validates image links against the real vault filesystem
// (including suggestedPath and tool-produced directories), normalizes vault-internal absolute
// paths, and returns a map of link target -> canonical vault-relative path so the frontend can
// rebase relative image links cleanly regardless of where the user saves the draft (#477).
func sanitizeHallucinatedImagesWithMeta(
	md, vaultDir, activeFile, suggestedPath, originalContent, instruction string,
	contextRefs []workspaceContextRef,
	extraFiles []string,
) (string, map[string]string) {
	text := strings.ReplaceAll(md, "\r\n", "\n")
	if !strings.Contains(text, "![") {
		return text, nil
	}

	knownText := originalContent + "\n" + instruction
	refDirs := make([]string, 0, len(contextRefs)+len(extraFiles)+4)
	seenDir := map[string]bool{}
	addRefDir := func(raw string) {
		d := strings.Trim(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"), "/")
		if d == "" || d == "." {
			return
		}
		if !seenDir[d] {
			seenDir[d] = true
			refDirs = append(refDirs, d)
		}
	}
	dirOfFile := func(f string) string {
		clean := strings.Trim(strings.ReplaceAll(strings.TrimSpace(f), "\\", "/"), "/")
		if clean == "" {
			return ""
		}
		d := path.Dir(clean)
		if d == "." || d == "/" {
			return ""
		}
		return d
	}

	// Highest priority: suggestedPath directory (new drafts often save assets next to suggestedPath)
	preferredBaseDir := ""
	if d := dirOfFile(suggestedPath); d != "" {
		preferredBaseDir = d
		addRefDir(d)
	}
	if d := dirOfFile(activeFile); d != "" {
		if preferredBaseDir == "" {
			preferredBaseDir = d
		}
		addRefDir(d)
	}
	for _, ef := range extraFiles {
		addRefDir(dirOfFile(ef))
	}
	for _, ref := range contextRefs {
		knownText += "\n" + ref.Content
		d := strings.TrimSuffix(ref.Path, "/")
		if ref.Kind == "file" {
			d = dirOfFile(d)
		}
		addRefDir(d)
	}

	vaultAbs := ""
	if strings.TrimSpace(vaultDir) != "" {
		if a, err := filepath.Abs(vaultDir); err == nil {
			vaultAbs = a
		}
	}

	// resolveVaultFile checks whether rawRel points to a real file inside vaultDir
	// and returns its canonical vault-relative slash path plus whether rawRel was an
	// absolute / file:// path that should be rewritten to a portable relative link.
	resolveVaultFile := func(rawRel string) (normRel string, wasAbs bool, ok bool) {
		if vaultAbs == "" {
			return "", false, false
		}
		clean := strings.TrimSpace(strings.ReplaceAll(rawRel, "\\", "/"))
		if clean == "" {
			return "", false, false
		}
		if idx := strings.IndexAny(clean, "?#"); idx >= 0 {
			clean = clean[:idx]
		}
		if clean == "" {
			return "", false, false
		}

		// Try both raw and URL-decoded variants (handles %E5... Chinese names and %20 spaces).
		variants := []string{clean}
		if dec, err := url.PathUnescape(clean); err == nil && dec != "" && dec != clean {
			variants = append(variants, dec)
		}

		for _, v := range variants {
			candAbs := v
			if strings.HasPrefix(strings.ToLower(candAbs), "file://") {
				candAbs = strings.TrimPrefix(candAbs, "file://")
				candAbs = strings.TrimPrefix(candAbs, "FILE://")
				// Windows file:///C:/... -> C:/...
				if len(candAbs) >= 3 && candAbs[0] == '/' && candAbs[2] == ':' {
					candAbs = candAbs[1:]
				}
			}
			native := filepath.FromSlash(candAbs)
			if filepath.IsAbs(native) {
				if absPath, aErr := filepath.Abs(native); aErr == nil {
					if rel, rErr := filepath.Rel(vaultAbs, absPath); rErr == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
						if info, stErr := os.Stat(absPath); stErr == nil && !info.IsDir() {
							return filepath.ToSlash(rel), true, true
						}
					}
				}
				continue
			}
			if strings.Contains(v, ":") || strings.HasPrefix(v, "/") {
				continue
			}
			relClean := strings.TrimPrefix(v, "./")
			if relClean == "" {
				continue
			}
			cands := make([]string, 0, len(refDirs)*3+3)
			// Prefer refDirs (starting with suggestedPath dir) before vault root so
			// `./assets/01.png` resolves to the newly drafted article's own assets first.
			for _, d := range refDirs {
				cands = append(cands, d+"/"+relClean)
			}
			cands = append(cands, relClean)
			if !strings.Contains(relClean, "/") {
				for _, d := range refDirs {
					cands = append(cands, d+"/assets/"+relClean, d+"/images/"+relClean)
				}
				cands = append(cands, "assets/"+relClean, "images/"+relClean)
			}
			for _, cand := range cands {
				if abs, norm, err := resolveVaultRelPathWithOpts(vaultDir, cand, false, true); err == nil {
					if info, stErr := os.Stat(abs); stErr == nil && !info.IsDir() {
						return norm, false, true
					}
				}
			}
		}
		return "", false, false
	}

	resolvedImages := map[string]string{}

	validateAndNormalizeTarget := func(rawTarget string) (finalTarget string, valid bool) {
		t := strings.TrimSpace(rawTarget)
		if t == "" {
			return "", false
		}
		titleSuffix := ""
		if sp := strings.IndexAny(t, " \t"); sp > 0 && !strings.HasPrefix(t, "<") {
			titleSuffix = t[sp:]
			t = strings.TrimSpace(t[:sp])
		}
		wrappedAngle := strings.HasPrefix(t, "<") && strings.HasSuffix(t, ">")
		bare := strings.Trim(t, "<>")
		if bare == "" {
			return "", false
		}
		low := strings.ToLower(bare)
		if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "data:") {
			if strings.Contains(knownText, bare) {
				return rawTarget, true
			}
			return "", false
		}
		if normRel, wasAbs, ok := resolveVaultFile(bare); ok {
			if wasAbs {
				rewritten := relSlashBetweenDirs(preferredBaseDir, normRel)
				resolvedImages[rewritten] = normRel
				if wrappedAngle || strings.ContainsAny(rewritten, " \t") {
					return "<" + rewritten + ">" + titleSuffix, true
				}
				return rewritten + titleSuffix, true
			}
			resolvedImages[bare] = normRel
			return rawTarget, true
		}
		if strings.Contains(knownText, bare) {
			return rawTarget, true
		}
		return "", false
	}

	makeCue := func(label string) string {
		clean := strings.TrimSpace(label)
		if clean == "" {
			clean = "此处可补充配图或实操截图"
		}
		return "> 📷 建议配图：" + clean
	}

	lines := strings.Split(text, "\n")
	inFence := false
	fenceChar := byte(0)
	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if len(trimmed) >= 3 && (strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")) {
			ch := trimmed[0]
			if !inFence {
				inFence = true
				fenceChar = ch
			} else if ch == fenceChar {
				inFence = false
			}
			continue
		}
		if inFence || !strings.Contains(ln, "![") {
			continue
		}
		next := reWikiEmbedInline.ReplaceAllStringFunc(ln, func(tok string) string {
			inner := tok[3 : len(tok)-2]
			target := inner
			alias := ""
			if pipe := strings.Index(inner, "|"); pipe >= 0 {
				target = strings.TrimSpace(inner[:pipe])
				alias = strings.TrimSpace(inner[pipe+1:])
			}
			if hash := strings.Index(target, "#"); hash >= 0 {
				target = strings.TrimSpace(target[:hash])
			}
			if rewritten, ok := validateAndNormalizeTarget(target); ok {
				if rewritten != target {
					if alias != "" {
						return "![[" + rewritten + "|" + alias + "]]"
					}
					return "![[" + rewritten + "]]"
				}
				return tok
			}
			label := alias
			if label == "" || strings.Contains(label, "×") || isNumericString(label) {
				label = strings.TrimSuffix(filepath.Base(target), filepath.Ext(target))
			}
			return makeCue(label)
		})
		next = reMDImageInline.ReplaceAllStringFunc(next, func(tok string) string {
			m := reMDImageInline.FindStringSubmatch(tok)
			if len(m) < 3 {
				return tok
			}
			alt, href := m[1], m[2]
			if rewritten, ok := validateAndNormalizeTarget(href); ok {
				if rewritten != href {
					return "![" + alt + "](" + rewritten + ")"
				}
				return tok
			}
			label := strings.TrimSpace(alt)
			if label == "" {
				label = strings.TrimSuffix(filepath.Base(strings.TrimSpace(href)), filepath.Ext(strings.TrimSpace(href)))
			}
			return makeCue(label)
		})
		lines[i] = next
	}
	if len(resolvedImages) == 0 {
		return strings.Join(lines, "\n"), nil
	}
	return strings.Join(lines, "\n"), resolvedImages
}

func collectTrackerSavedFiles(tracker *harnessResearchTracker) []string {
	if tracker == nil {
		return nil
	}
	out := make([]string, 0, len(tracker.DownloadedFiles)+len(tracker.Steps))
	seen := map[string]bool{}
	add := func(p string) {
		clean := strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
		if clean == "" || seen[clean] {
			return
		}
		seen[clean] = true
		out = append(out, clean)
	}
	for _, dl := range tracker.DownloadedFiles {
		add(dl.Path)
	}
	for _, st := range tracker.Steps {
		if st.SavedAs != "" {
			add(st.SavedAs)
		}
	}
	return out
}

func isNumericString(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
