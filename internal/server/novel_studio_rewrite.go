package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yang0/handraw-client/internal/providers"
)

type novelRewriteJob struct {
	ID         string             `json:"id"`
	ProjectDir string             `json:"projectDir"`
	Adaptation string             `json:"adaptation"`
	Status     string             `json:"status"` // running | done | stopped | error
	Total      int                `json:"total"`
	Completed  int                `json:"completed"`
	Failed     int                `json:"failed"`
	CurrentKey string             `json:"currentKey,omitempty"`
	CurrentLbl string             `json:"currentLabel,omitempty"`
	LastError  string             `json:"lastError,omitempty"`
	StartedAt  string             `json:"startedAt"`
	UpdatedAt  string             `json:"updatedAt"`
	cancel     context.CancelFunc `json:"-"`
}

var (
	novelRewriteMu   sync.Mutex
	novelRewriteJobs = map[string]*novelRewriteJob{}
)

func recipePresetGuidance(preset string) string {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "first_person_hook":
		return "改为「第一人称」强代入感爆款推文口吻：开头前 3 句必须制造强烈悬念/冲突钩子，节奏紧凑、短句为主、删掉冗长铺垫，结尾留强卡点。"
	case "faithful_compact":
		return "「精简忠实版」：严格忠于原作叙事视角、人设与核心剧情，删去注水重复与拖沓心理描写，压缩约 40% 字数，保留原著文风与精彩金句。"
	case "suspense_fast":
		return "「悬疑快节奏版」：强化悬念、反差与情绪张力，把平铺直叙改为高能推进，突出关键伏笔与反转瞬间。"
	case "custom":
		return "严格遵循下方用户自定义改写指令，同时确保剧情连贯、无错别字。"
	default: // comic_script
		return "改为「沉浸漫剧剧本 / 漫画改编稿」：突出可见的画面动作、神态、场景氛围与精炼有张力的角色对白（用中文「」或“”包裹）；大幅精简抽象心理独白，让每一段都能直接转化为漫画分镜。"
	}
}

func adaptationRelPathForSource(sourceKey, title string, seq int) string {
	if !strings.Contains(sourceKey, "::seg:") && strings.HasSuffix(strings.ToLower(sourceKey), ".md") {
		return sourceKey
	}
	parts := strings.SplitN(sourceKey, "::seg:", 2)
	vol := parts[0]
	if seq <= 0 && len(parts) == 2 {
		if n, err := strconv.Atoi(parts[1]); err == nil {
			seq = n + 1
		}
	}
	fname := formatChapterFileName(max(1, seq), title)
	if vol != "" {
		return path.Join(vol, fname)
	}
	return fname
}

func writeAdaptationFile(projectAbs, adaptation, relPath, title, body, sourceKey string, sourceChapters []string, handoffSummary string) (string, error) {
	adaptRoot := filepath.Join(projectAbs, novelStudioAdaptationsDir, adaptation)
	abs, norm, err := safeNovelSubPath(adaptRoot, relPath)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", err
	}
	meta := map[string]string{
		"type":   "novel_adaptation",
		"status": "rewritten",
	}
	if raw, rErr := os.ReadFile(abs); rErr == nil {
		existing, _, _ := parseSimpleYAMLFrontmatter(string(raw))
		for k, v := range existing {
			meta[k] = v
		}
	}
	if strings.TrimSpace(title) != "" {
		meta["title"] = strings.TrimSpace(title)
	}
	if strings.TrimSpace(sourceKey) != "" {
		meta["sourceKey"] = strings.TrimSpace(sourceKey)
	}
	if len(sourceChapters) > 0 {
		b, _ := json.Marshal(sourceChapters)
		meta["sourceChapters"] = string(b)
	}
	if strings.TrimSpace(handoffSummary) != "" {
		meta["handoffSummary"] = strings.TrimSpace(handoffSummary)
	}
	if meta["status"] == "" || meta["status"] == "draft" {
		meta["status"] = "rewritten"
	}
	meta["updatedAt"] = time.Now().UTC().Format(time.RFC3339)
	out := renderSimpleYAMLFrontmatter(meta, []string{"type", "title", "seq", "sourceKey", "sourceChapters", "status", "canvasId", "doneImages", "handoffSummary", "updatedAt"}, normalizeNovelRawText(body))
	if err := os.WriteFile(abs, []byte(out), 0o644); err != nil {
		return "", err
	}
	return norm, nil
}

func (s *Server) buildCastRosterPrompt(assetKitID string) string {
	id := strings.TrimSpace(assetKitID)
	if id == "" || s.DB == nil {
		return ""
	}
	s.assetKitMu.Lock()
	kit, err := s.loadAssetKitDocUnlocked(id)
	s.assetKitMu.Unlock()
	if err != nil || kit == nil || len(kit.Characters) == 0 {
		return ""
	}
	var lines []string
	for i, ch := range kit.Characters {
		if i >= 24 {
			break
		}
		alias := ""
		if len(ch.Aliases) > 0 {
			alias = "（别名：" + strings.Join(ch.Aliases, "、") + "）"
		}
		lines = append(lines, fmt.Sprintf("- %s%s：%s", ch.Name, alias, makeSnippetLead(ch.Appearance, 60)))
	}
	return "【本项目已确认核心角色（严禁擅自改名或违背基本设定）】\n" + strings.Join(lines, "\n")
}

func (s *Server) executeSingleNovelRewrite(ctx context.Context, projAbs, adaptation, sourceKey string, sourceChapters []string, customTitle, prevHandoff, modelRef string) (string, string, string, error) {
	m, _ := loadNovelStudioManifest(projAbs)
	recipe := loadAdaptationRecipe(projAbs, adaptation)

	keys := sourceChapters
	if len(keys) == 0 && sourceKey != "" {
		keys = []string{sourceKey}
	}
	if len(keys) == 0 {
		return "", "", "", bad("缺少要改写的原作章节")
	}

	var srcBuf strings.Builder
	firstTitle := ""
	for _, k := range keys {
		t, b, _, _, _, err := readOriginalChapterText(projAbs, k)
		if err != nil {
			return "", "", "", err
		}
		if firstTitle == "" {
			firstTitle = t
		}
		if srcBuf.Len() > 0 {
			srcBuf.WriteString("\n\n---\n\n")
		}
		fmt.Fprintf(&srcBuf, "【%s】\n%s", t, strings.TrimSpace(b))
	}
	title := firstStr(strings.TrimSpace(customTitle), firstTitle, "未命名章节")
	origText := srcBuf.String()
	// Cap input at ~18,000 runes to keep LLM quality and latency stable.
	origRunes := []rune(origText)
	if len(origRunes) > 18000 {
		origText = string(origRunes[:18000])
	}

	targetRunes := recipe.TargetRunes
	if targetRunes <= 0 {
		targetRunes = 1800
	}
	if targetRunes < 200 {
		targetRunes = 200
	}
	if targetRunes > 30000 {
		targetRunes = 30000
	}
	skill := getNovelRewriteSkill(recipe.Preset)
	effFormat := resolveEffectiveRewriteFormat(recipe.Format, recipe.FormatManual, skill)
	var sys strings.Builder
	sys.WriteString("你是资深小说改编与漫剧编剧。请严格按照以下内置 Skill、输出格式与改写参数，将给定原作改写为高质量中文改编稿。\n\n")
	sys.WriteString(skill.Prompt + "\n\n")
	sys.WriteString(novelRewriteFormatInstructions(effFormat) + "\n")
	if recipe.DeAI && skill.ID != "human_fiction" {
		sys.WriteString(novelRewriteDeAIOverlay + "\n")
	}
	if skill.ID == "first_person_hook" || effFormat == "promo_script" {
		sys.WriteString("\n【叙事视角（强制）】严格使用第一人称「我」（即使原作是第三人称，也必须彻底改写为「我」的亲历视角；严禁用主角的第三人称姓名称呼自己，仅在场头 `人物：` 行写 `主角名（我）` 绑定角色）。\n")
	} else if recipe.NarrativePOV != "" {
		sys.WriteString("\n【叙事视角参考】" + recipe.NarrativePOV + "\n")
	}
	fmt.Fprintf(&sys, "【目标字数】严格贴近约 %d 字（允许 ±15%% 浮动；宁精勿水，也不要无故截短）。\n", targetRunes)
	if recipe.KeepDialogues {
		sys.WriteString("【对白要求】保留并提炼原作中的高光对白，让人物性格鲜明。\n")
	}
	if strings.TrimSpace(recipe.StylePrompt) != "" {
		sys.WriteString("【用户附加改写指令（高优先级）】" + strings.TrimSpace(recipe.StylePrompt) + "\n")
	}
	if roster := s.buildCastRosterPrompt(m.AssetKitID); roster != "" {
		sys.WriteString("\n" + roster + "\n")
	}
	sys.WriteString(`
最后注意：不要用 Markdown 代码块包裹整篇输出；不要输出「好的，以下是改写后的内容」之类寒暄。
在正文/剧本最后单独一行写 ` + "`---HANDOFF---`" + `，紧接着用 1–2 句话（≤80字）写出本章结尾的剧情衔接摘要（供下一章改写保持连贯）。`)

	var user strings.Builder
	if strings.TrimSpace(prevHandoff) != "" {
		fmt.Fprintf(&user, "【上一章改写衔接摘要】\n%s\n\n", strings.TrimSpace(prevHandoff))
	}
	fmt.Fprintf(&user, "【本集/本章标题】%s\n\n【原作内容】\n%s", title, origText)

	maxTok := 4096
	if targetRunes >= 2000 {
		maxTok = targetRunes * 2
	}
	if maxTok > 16384 {
		maxTok = 16384
	}

	chatRes, err := s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:   strings.TrimSpace(modelRef),
		Scene:      "article",
		Capability: "text",
		System:     sys.String(),
		Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
		JSONMode:   false,
		MaxTokens:  maxTok,
	})
	if err != nil {
		return "", "", "", err
	}
	rawOut := strings.TrimSpace(asString(chatRes["text"]))
	if rawOut == "" {
		return "", "", "", bad("AI 返回了空内容，请重试")
	}
	bodyOut := rawOut
	handoff := ""
	if idx := strings.LastIndex(rawOut, "---HANDOFF---"); idx >= 0 {
		bodyOut = strings.TrimSpace(rawOut[:idx])
		handoff = strings.TrimSpace(rawOut[idx+len("---HANDOFF---"):])
		handoff = strings.ReplaceAll(handoff, "\n", " ")
		if utf8.RuneCountInString(handoff) > 120 {
			handoff = string([]rune(handoff)[:120])
		}
	}
	if handoff == "" {
		handoff = makeSnippetLead(bodyOut, 65)
	}

	relPath := adaptationRelPathForSource(keys[0], title, 0)
	if len(keys) > 1 {
		relPath = path.Join("_合集", sanitizeNovelName(title, "合集")+".md")
	}
	// If an adaptation file already exists for this sourceKey, overwrite it in place.
	adaptMap, _ := scanAdaptationMap(projAbs, adaptation)
	if ex, ok := adaptMap[keys[0]]; ok && (len(keys) == 1 || len(ex.sourceChapters) == len(keys)) {
		relPath = ex.relPath
	}

	savedRel, err := writeAdaptationFile(projAbs, adaptation, relPath, title, bodyOut+"\n", keys[0], keys, handoff)
	if err != nil {
		return "", "", "", err
	}
	return bodyOut, handoff, savedRel, nil
}

// --- HTTP Handlers ---

func (s *Server) novelStudioCreateAdaptation(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir    string                `json:"dir"`
		Name   string                `json:"name"`
		Recipe NovelAdaptationRecipe `json:"recipe"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	projAbs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	name := sanitizeNovelName(body.Name, "新改编本")
	rec := body.Recipe
	if rec.Preset == "" {
		rec = defaultNovelStudioRecipe(name)
	}
	if err := saveAdaptationRecipe(projAbs, name, rec); err != nil {
		return nil, err
	}
	if m, mErr := loadNovelStudioManifest(projAbs); mErr == nil {
		m.ActiveAdaptation = name
		_ = saveNovelStudioManifest(projAbs, m)
	}
	return map[string]any{"ok": true, "name": name, "adaptations": listNovelStudioAdaptations(projAbs)}, nil
}

func (s *Server) novelStudioSaveRecipe(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir        string                `json:"dir"`
		Adaptation string                `json:"adaptation"`
		Recipe     NovelAdaptationRecipe `json:"recipe"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	projAbs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	m, _ := loadNovelStudioManifest(projAbs)
	adaptation := firstStr(strings.TrimSpace(body.Adaptation), m.ActiveAdaptation, novelStudioDefaultAdaptation)
	if err := saveAdaptationRecipe(projAbs, adaptation, body.Recipe); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "recipe": loadAdaptationRecipe(projAbs, adaptation)}, nil
}

func (s *Server) novelStudioSaveAdaptation(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir            string   `json:"dir"`
		Adaptation     string   `json:"adaptation"`
		AdaptationPath string   `json:"adaptationPath"`
		SourceKey      string   `json:"sourceKey"`
		SourceChapters []string `json:"sourceChapters"`
		Title          string   `json:"title"`
		Content        string   `json:"content"`
		HandoffSummary string   `json:"handoffSummary"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	projAbs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	m, _ := loadNovelStudioManifest(projAbs)
	adaptation := firstStr(strings.TrimSpace(body.Adaptation), m.ActiveAdaptation, novelStudioDefaultAdaptation)
	relPath := strings.TrimSpace(body.AdaptationPath)
	if relPath == "" {
		relPath = adaptationRelPathForSource(body.SourceKey, body.Title, 0)
	}
	srcs := body.SourceChapters
	if len(srcs) == 0 && body.SourceKey != "" {
		srcs = []string{body.SourceKey}
	}
	saved, err := writeAdaptationFile(projAbs, adaptation, relPath, body.Title, body.Content, body.SourceKey, srcs, body.HandoffSummary)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "adaptationPath": saved}, nil
}

func (s *Server) novelStudioCreateBundle(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir        string   `json:"dir"`
		Adaptation string   `json:"adaptation"`
		Title      string   `json:"title"`
		SourceKeys []string `json:"sourceKeys"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if len(body.SourceKeys) < 2 {
		return nil, bad("请至少选择 2 章原作来创建合集改写")
	}
	projAbs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	m, _ := loadNovelStudioManifest(projAbs)
	adaptation := firstStr(strings.TrimSpace(body.Adaptation), m.ActiveAdaptation, novelStudioDefaultAdaptation)
	title := firstStr(strings.TrimSpace(body.Title), fmt.Sprintf("合集（共%d章）", len(body.SourceKeys)))
	relPath := path.Join("_合集", sanitizeNovelName(title, "合集")+".md")
	saved, err := writeAdaptationFile(projAbs, adaptation, relPath, title, "", body.SourceKeys[0], body.SourceKeys, "")
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "adaptationPath": saved, "title": title, "sourceChapters": body.SourceKeys}, nil
}

func (s *Server) novelStudioRewriteOne(w http.ResponseWriter, r *http.Request) (any, error) {
	_ = w
	var body struct {
		Dir            string                 `json:"dir"`
		Adaptation     string                 `json:"adaptation"`
		SourceKey      string                 `json:"sourceKey"`
		SourceChapters []string               `json:"sourceChapters"`
		Title          string                 `json:"title"`
		PrevHandoff    string                 `json:"prevHandoff"`
		ModelRef       string                 `json:"modelRef"`
		Recipe         *NovelAdaptationRecipe `json:"recipe,omitempty"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	projAbs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	m, _ := loadNovelStudioManifest(projAbs)
	adaptation := firstStr(strings.TrimSpace(body.Adaptation), m.ActiveAdaptation, novelStudioDefaultAdaptation)
	if body.Recipe != nil && strings.TrimSpace(body.Recipe.Preset) != "" {
		_ = saveAdaptationRecipe(projAbs, adaptation, *body.Recipe)
	}
	text, handoff, savedRel, err := s.executeSingleNovelRewrite(r.Context(), projAbs, adaptation, body.SourceKey, body.SourceChapters, body.Title, body.PrevHandoff, body.ModelRef)
	if err != nil {
		return nil, bad("AI 改写失败：" + err.Error())
	}
	return map[string]any{
		"ok":             true,
		"adaptationPath": savedRel,
		"adaptationText": text,
		"handoffSummary": handoff,
	}, nil
}

func (s *Server) novelStudioBatchRewriteStart(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir            string                 `json:"dir"`
		Adaptation     string                 `json:"adaptation"`
		ChapterKeys    []string               `json:"chapterKeys"`
		SkipExisting   bool                   `json:"skipExisting"`
		ModelRef       string                 `json:"modelRef"`
		InitialHandoff string                 `json:"initialHandoff"`
		Recipe         *NovelAdaptationRecipe `json:"recipe,omitempty"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if len(body.ChapterKeys) == 0 {
		return nil, bad("请至少选择 1 章进行批量改写")
	}
	projAbs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	m, _ := loadNovelStudioManifest(projAbs)
	adaptation := firstStr(strings.TrimSpace(body.Adaptation), m.ActiveAdaptation, novelStudioDefaultAdaptation)
	if body.Recipe != nil && strings.TrimSpace(body.Recipe.Preset) != "" {
		_ = saveAdaptationRecipe(projAbs, adaptation, *body.Recipe)
	}

	adaptMap, _ := scanAdaptationMap(projAbs, adaptation)
	var queue []string
	prevHandoff := strings.TrimSpace(body.InitialHandoff)
	for _, k := range body.ChapterKeys {
		if body.SkipExisting {
			if ex, ok := adaptMap[k]; ok {
				if ex.handoffSummary != "" {
					prevHandoff = ex.handoffSummary
				}
				continue
			}
		}
		queue = append(queue, k)
	}
	if len(queue) == 0 {
		return nil, bad("所选章节均已有改写稿（如需重写请取消勾选「跳过已改写」）")
	}

	ctx, cancel := context.WithCancel(context.Background())
	now := time.Now().UTC().Format(time.RFC3339)
	job := &novelRewriteJob{
		ID:         "nrw_" + newShortID(),
		ProjectDir: projAbs,
		Adaptation: adaptation,
		Status:     "running",
		Total:      len(queue),
		StartedAt:  now,
		UpdatedAt:  now,
		cancel:     cancel,
	}
	novelRewriteMu.Lock()
	novelRewriteJobs[job.ID] = job
	novelRewriteMu.Unlock()

	go func(startHandoff string) {
		defer cancel()
		handoff := startHandoff
		for _, k := range queue {
			if ctx.Err() != nil {
				novelRewriteMu.Lock()
				job.Status = "stopped"
				job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				novelRewriteMu.Unlock()
				return
			}
			t, _, _, _, _, _ := readOriginalChapterText(projAbs, k)
			novelRewriteMu.Lock()
			job.CurrentKey = k
			job.CurrentLbl = firstStr(t, k)
			job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			novelRewriteMu.Unlock()

			_, nextHandoff, _, rErr := s.executeSingleNovelRewrite(ctx, projAbs, adaptation, k, []string{k}, t, handoff, body.ModelRef)
			novelRewriteMu.Lock()
			if rErr != nil {
				job.Failed++
				job.LastError = rErr.Error()
			} else {
				job.Completed++
				if nextHandoff != "" {
					handoff = nextHandoff
				}
			}
			job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			novelRewriteMu.Unlock()
		}
		novelRewriteMu.Lock()
		if job.Status == "running" {
			if job.Failed > 0 && job.Completed == 0 {
				job.Status = "error"
			} else {
				job.Status = "done"
			}
			job.CurrentKey = ""
			job.CurrentLbl = ""
			job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		}
		novelRewriteMu.Unlock()
	}(prevHandoff)

	return map[string]any{"ok": true, "job": job}, nil
}

func (s *Server) novelStudioBatchRewriteStatus(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.URL.Query().Get("jobId"))
	novelRewriteMu.Lock()
	defer novelRewriteMu.Unlock()
	if id != "" {
		if j, ok := novelRewriteJobs[id]; ok {
			cp := *j
			return map[string]any{"job": cp}, nil
		}
		return map[string]any{"job": nil}, nil
	}
	dir := strings.TrimSpace(r.URL.Query().Get("dir"))
	var latest *novelRewriteJob
	for _, j := range novelRewriteJobs {
		if dir != "" && !sameVaultPath(j.ProjectDir, dir) {
			continue
		}
		if latest == nil || j.StartedAt > latest.StartedAt {
			latest = j
		}
	}
	if latest == nil {
		return map[string]any{"job": nil}, nil
	}
	cp := *latest
	return map[string]any{"job": cp}, nil
}

func (s *Server) novelStudioBatchRewriteStop(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		JobID string `json:"jobId"`
	}
	_ = decode(r, &body)
	novelRewriteMu.Lock()
	defer novelRewriteMu.Unlock()
	if j, ok := novelRewriteJobs[strings.TrimSpace(body.JobID)]; ok && j.cancel != nil {
		j.cancel()
		j.Status = "stopped"
		j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		return map[string]any{"ok": true}, nil
	}
	return map[string]any{"ok": false}, nil
}
