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
	ID          string             `json:"id"`
	ProjectDir  string             `json:"projectDir"`
	Adaptation  string             `json:"adaptation"`
	Status      string             `json:"status"` // running | done | stopped | error
	Total       int                `json:"total"`
	Completed   int                `json:"completed"`
	Failed      int                `json:"failed"`
	Concurrency int                `json:"concurrency,omitempty"`
	Active      int                `json:"active,omitempty"`
	DurationMs  int64              `json:"durationMs,omitempty"`
	CurrentKey  string             `json:"currentKey,omitempty"`
	CurrentLbl  string             `json:"currentLabel,omitempty"`
	LastError   string             `json:"lastError,omitempty"`
	StartedAt   string             `json:"startedAt"`
	UpdatedAt   string             `json:"updatedAt"`
	cancel      context.CancelFunc `json:"-"`
}

var (
	novelRewriteMu   sync.Mutex
	novelRewriteJobs = map[string]*novelRewriteJob{}
)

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

func writeAdaptationFile(projectAbs, adaptation, relPath, title, body, sourceKey string, sourceChapters []string, handoffSummary, format, narrativePov string) (string, error) {
	adaptRoot := filepath.Join(projectAbs, novelStudioAdaptationsDir, adaptation)
	abs, norm, err := safeNovelSubPath(adaptRoot, relPath)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", err
	}
	novelStudioWriteMu.Lock()
	defer novelStudioWriteMu.Unlock()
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
	if f := normalizeRewriteFormatValue(format); f != "" {
		meta["format"] = f
	}
	if pov := strings.TrimSpace(narrativePov); pov != "" {
		meta["narrativePov"] = pov
	}
	if meta["status"] == "" || meta["status"] == "draft" {
		meta["status"] = "rewritten"
	}
	meta["updatedAt"] = time.Now().UTC().Format(time.RFC3339)
	out := renderSimpleYAMLFrontmatter(meta, []string{"type", "title", "seq", "sourceKey", "sourceChapters", "format", "narrativePov", "status", "canvasId", "doneImages", "handoffSummary", "updatedAt"}, normalizeNovelRawText(body))
	if err := os.WriteFile(abs, []byte(out), 0o644); err != nil {
		return "", err
	}
	return norm, nil
}

func (s *Server) loadAssetKitCharacters(assetKitID string) []NovelCharacter {
	id := strings.TrimSpace(assetKitID)
	if id == "" || s.DB == nil {
		return nil
	}
	s.assetKitMu.Lock()
	kit, err := s.loadAssetKitDocUnlocked(id)
	s.assetKitMu.Unlock()
	if err != nil || kit == nil || len(kit.Characters) == 0 {
		return nil
	}
	return append([]NovelCharacter(nil), kit.Characters...)
}

func (s *Server) buildCastRosterPrompt(assetKitID string) string {
	return buildCastRosterPromptForText(s.loadAssetKitCharacters(assetKitID), "")
}

// buildCastRosterPromptForText prunes the cast roster to characters actually mentioned in origText
// (plus up to 3 core anchor characters) to save prompt tokens and keep single/batch rewrites fast.
func buildCastRosterPromptForText(chars []NovelCharacter, origText string) string {
	if len(chars) == 0 {
		return ""
	}
	filterText := strings.TrimSpace(origText)
	var picked []NovelCharacter
	seen := map[string]bool{}
	add := func(ch NovelCharacter) {
		k := normEntityKey(ch.Name)
		if k == "" || seen[k] || len(picked) >= 16 {
			return
		}
		seen[k] = true
		picked = append(picked, ch)
	}
	if filterText == "" {
		for _, ch := range chars {
			add(ch)
		}
	} else {
		// 1. Keep up to 3 core characters as anchor even if referenced indirectly.
		coreAdded := 0
		for _, ch := range chars {
			if strings.EqualFold(strings.TrimSpace(ch.Scope), "core") {
				add(ch)
				coreAdded++
				if coreAdded >= 3 {
					break
				}
			}
		}
		// 2. Include any character whose name or >=2-rune alias appears in the chapter text.
		for _, ch := range chars {
			matched := utf8.RuneCountInString(strings.TrimSpace(ch.Name)) >= 2 && strings.Contains(filterText, strings.TrimSpace(ch.Name))
			if !matched {
				for _, al := range ch.Aliases {
					a := strings.TrimSpace(al)
					if utf8.RuneCountInString(a) >= 2 && strings.Contains(filterText, a) {
						matched = true
						break
					}
				}
			}
			if matched {
				add(ch)
			}
		}
	}
	if len(picked) == 0 {
		return ""
	}
	lines := make([]string, 0, len(picked))
	for _, ch := range picked {
		alias := ""
		if len(ch.Aliases) > 0 {
			al := ch.Aliases
			if len(al) > 4 {
				al = al[:4]
			}
			alias = "（别名：" + strings.Join(al, "、") + "）"
		}
		lines = append(lines, fmt.Sprintf("- %s%s：%s", ch.Name, alias, makeSnippetLead(ch.Appearance, 50)))
	}
	return "【本章涉及/核心角色（严禁擅自改名或违背基本设定）】\n" + strings.Join(lines, "\n")
}

// If the model omits the handoff, carry the end of the spoken story forward
// instead of the title, wardrobe and scene setup at the start of the script.
func promoSpokenTail(body string) string {
	script := parseNovelScript(body, 1)
	if len(script.pages) == 0 {
		return ""
	}
	var lines []string
	for _, cue := range script.pages[0] {
		switch cue.kind {
		case "旁白框", "对白气泡":
			lines = append(lines, cue.text)
		}
	}
	tail := []rune(strings.Join(lines, " "))
	if len(tail) > 120 {
		return "…" + string(tail[len(tail)-119:])
	}
	return string(tail)
}

// scriptStoryTail builds a format-aware ending excerpt when the model omits
// ---HANDOFF--- so script_md, script_triangle and prose also carry the chapter's
// ending beat instead of grabbing the opening title or scene header.
func scriptStoryTail(body, format string) string {
	if format == "promo_script" {
		if tail := promoSpokenTail(body); tail != "" {
			return tail
		}
	}
	var story []string
	inCast := false
	for _, raw := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			inCast = false
			continue
		}
		if line == "---HANDOFF---" {
			break
		}
		if strings.HasPrefix(line, "#") || line == "---" || strings.HasPrefix(line, "人物：") || strings.HasPrefix(line, "人物:") {
			inCast = line == "人物：" || line == "人物:"
			continue
		}
		if inCast {
			continue
		}
		if strings.HasPrefix(line, "场景：") || strings.HasPrefix(line, "场景:") ||
			strings.HasPrefix(line, "[场景]") || strings.HasPrefix(line, "[画面]") ||
			strings.HasPrefix(line, "[SFX]") || strings.HasPrefix(line, "[连续性]") ||
			strings.HasPrefix(line, "[转场]") || strings.HasPrefix(line, "[画面文字]") ||
			strings.HasPrefix(line, "【音效】") || strings.HasPrefix(line, "【字幕】") ||
			strings.HasPrefix(line, "【闪回】") || strings.HasPrefix(line, "【切至】") {
			continue
		}
		if isTriangleSceneHeader(line) {
			continue
		}
		cleaned := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "▲"), "△"))
		if cleaned == "" {
			continue
		}
		story = append(story, cleaned)
	}
	if len(story) == 0 {
		return ""
	}
	joined := strings.Join(story, " ")
	r := []rune(joined)
	if len(r) > 120 {
		return "…" + string(r[len(r)-119:])
	}
	return joined
}

func buildWorldArtBiblePrompt(m *NovelStudioManifest) string {
	if m == nil {
		return ""
	}
	var parts []string
	if g := strings.TrimSpace(m.Genre); g != "" {
		parts = append(parts, "- 题材类型："+g)
	}
	if e := strings.TrimSpace(m.EraSpec); e != "" {
		parts = append(parts, "- 时代与服制建筑基准："+e)
	}
	if w := strings.TrimSpace(m.WorldSetting); w != "" {
		parts = append(parts, "- 世界观与视觉氛围："+w)
	}
	if len(parts) == 0 {
		return ""
	}
	return "【作品时代与世界观基准（改写与画面/动作描写严禁违背时代服制、器物与世界规则）】\n" + strings.Join(parts, "\n")
}

// makeChapterTailHandoff builds a lightweight continuity cue from the previous chapter's outline
// summary and tail text so concurrent batch rewrite workers do not have to wait serially (#677).
func makeChapterTailHandoff(outline map[string]NovelOutlineEntry, prevKey, prevOrigText string) string {
	var parts []string
	if entry, ok := outline[prevKey]; ok {
		if sum := strings.TrimSpace(entry.Summary); sum != "" {
			parts = append(parts, "上章梗概："+sum)
		}
	}
	tail := strings.TrimSpace(prevOrigText)
	if tail != "" {
		r := []rune(tail)
		if len(r) > 220 {
			tail = "…" + strings.TrimSpace(string(r[len(r)-220:]))
		}
		tail = strings.Join(strings.Fields(tail), " ")
		parts = append(parts, "上章结尾："+tail)
	}
	return strings.Join(parts, "；")
}

func (r NovelAdaptationRecipe) rewriteTarget(sourceRunes int) int {
	// Older recipes persisted 1800 even when the user had never chosen a length.
	if r.TargetMode == "half" || r.TargetRunes <= 0 || (r.TargetMode == "" && r.TargetRunes == 1800) {
		return max(1, (sourceRunes+1)/2)
	}
	return min(30000, max(200, r.TargetRunes))
}

func (s *Server) rewriteSkillRules(r NovelAdaptationRecipe) (string, error) {
	if r.Preset != "custom" || len(r.SkillIDs) == 0 {
		return "", nil
	}
	rules, used := s.buildSkillSystemSuffix(r.SkillIDs)
	if len(used) != len(r.SkillIDs) {
		return "", bad("部分改写 Skill 已停用或不存在，请重新选择或移除")
	}
	return "请遵循以下改写 Skill 的写作规则，并保持指定的输出格式和目标字数。" + rules + "\n", nil
}

type singleRewriteOpts struct {
	projAbs           string
	adaptation        string
	sourceKey         string
	sourceChapters    []string
	customTitle       string
	prevHandoff       string
	modelRef          string
	knownRelPath      string
	preloadedRec      *NovelAdaptationRecipe
	preloadedManifest *NovelStudioManifest
	skillRules        string
	preloadedChars    []NovelCharacter
	charsLoaded       bool
	skipAdaptScan     bool
	onDelta           func(delta string)
}

func (s *Server) executeSingleNovelRewrite(ctx context.Context, projAbs, adaptation, sourceKey string, sourceChapters []string, customTitle, prevHandoff, modelRef string) (string, string, string, error) {
	return s.executeSingleNovelRewriteOpts(ctx, singleRewriteOpts{
		projAbs:        projAbs,
		adaptation:     adaptation,
		sourceKey:      sourceKey,
		sourceChapters: sourceChapters,
		customTitle:    customTitle,
		prevHandoff:    prevHandoff,
		modelRef:       modelRef,
	})
}

func (s *Server) executeSingleNovelRewriteOpts(ctx context.Context, opts singleRewriteOpts) (string, string, string, error) {
	projAbs := opts.projAbs
	adaptation := opts.adaptation
	var recipe NovelAdaptationRecipe
	if opts.preloadedRec != nil {
		recipe = *opts.preloadedRec
	} else {
		recipe = loadAdaptationRecipe(projAbs, adaptation)
	}
	manifest := opts.preloadedManifest
	if manifest == nil {
		manifest, _ = loadNovelStudioManifest(projAbs)
	}
	var kitChars []NovelCharacter
	if opts.charsLoaded {
		kitChars = opts.preloadedChars
	} else if manifest != nil {
		kitChars = s.loadAssetKitCharacters(manifest.AssetKitID)
	}

	keys := opts.sourceChapters
	if len(keys) == 0 && opts.sourceKey != "" {
		keys = []string{opts.sourceKey}
	}
	if len(keys) == 0 {
		return "", "", "", bad("缺少要改写的原作章节")
	}

	var srcBuf strings.Builder
	sourceRunes := 0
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
		sourceRunes += utf8.RuneCountInString(strings.TrimSpace(b))
		fmt.Fprintf(&srcBuf, "【%s】\n%s", t, strings.TrimSpace(b))
	}
	title := firstStr(strings.TrimSpace(opts.customTitle), firstTitle, "未命名章节")
	origText := srcBuf.String()
	// Cap input at ~18,000 runes to keep LLM quality and latency stable.
	origRunes := []rune(origText)
	if len(origRunes) > 18000 {
		origText = string(origRunes[:18000])
	}

	targetRunes := recipe.rewriteTarget(sourceRunes)
	rules := opts.skillRules
	if rules == "" {
		var err error
		rules, err = s.rewriteSkillRules(recipe)
		if err != nil {
			return "", "", "", err
		}
	}
	skill := getNovelRewriteSkill(recipe.Preset)
	effFormat := resolveEffectiveRewriteFormat(recipe.Format, recipe.FormatManual, skill)
	effPOV := strings.TrimSpace(recipe.NarrativePOV)
	if skill.ID == "first_person_hook" || effFormat == "promo_script" {
		effPOV = "first_person"
	} else if effPOV == "" && manifest != nil {
		effPOV = strings.TrimSpace(manifest.NarrativePOV)
	}
	var sys strings.Builder
	sys.WriteString("你是资深小说改编与漫剧编剧。请严格按照以下内置 Skill、输出格式与改写参数，将给定原作改写为高质量中文改编稿。\n\n")
	sys.WriteString(skill.Prompt + "\n\n")
	sys.WriteString(rules)
	sys.WriteString(novelRewriteFormatInstructions(effFormat) + "\n")
	if recipe.DeAI && skill.ID != "human_fiction" {
		sys.WriteString(novelRewriteDeAIOverlay + "\n")
	}
	if skill.ID == "first_person_hook" || effFormat == "promo_script" {
		sys.WriteString("\n【叙事视角（强制）】口播中始终以「我」讲亲历的故事。角色可自然叫出我的名字。人物表和画面描述按格式使用角色本名。\n")
	} else if effPOV != "" {
		sys.WriteString("\n【叙事视角参考】" + effPOV + "\n")
	}
	fmt.Fprintf(&sys, "【目标字数】严格贴近约 %d 字（允许 ±15%% 浮动；宁精勿水，也不要无故截短）。\n", targetRunes)
	if effFormat == "promo_script" {
		fmt.Fprintf(&sys, "【口播与换画面】目标字数只算旁白和对白正文。约 %d 个口播字预计写 %d 个 [画面]。交稿前按实际口播字数除以 25 复核镜头数，逐段补齐动作和反应。不得用画面说明抵扣口播字数，也不要为凑数拉长故事。\n", targetRunes, promoShotTarget(targetRunes))
	}
	if recipe.KeepDialogues {
		sys.WriteString("【对白要求】保留并提炼原作中的高光对白，让人物性格鲜明。\n")
	}
	if strings.TrimSpace(recipe.StylePrompt) != "" {
		sys.WriteString("【用户附加改写指令（高优先级）】" + strings.TrimSpace(recipe.StylePrompt) + "\n")
	}
	if bible := buildWorldArtBiblePrompt(manifest); bible != "" {
		sys.WriteString("\n" + bible + "\n")
	}
	if roster := buildCastRosterPromptForText(kitChars, origText); roster != "" {
		sys.WriteString("\n" + roster + "\n")
	}
	if skill.ID == "first_person_hook" || effFormat == "promo_script" {
		sys.WriteString(`
【交稿前只读旁白和对白】
在心中连读全文，跳过所有视觉说明、音效、角色标签和章末摘要。逐场检查：何时何地？谁在场，谁对谁说话？我为何这样做，结果怎样，又为何转到下一场？若需要回看画面、场头或上一章摘要才能答出，就在事情发生处用一句自然的旁白或对白补足原作已有的信息。闪回要能听出从何时进入、何时回到当下。悬念的触发事件必须听得见。保留原作刻意隐瞒的真相，禁止为补背景虚构细节。只交修正后的成稿，不输出检查过程。
`)
	}
	if effFormat == "promo_script" {
		sys.WriteString("\n" + novelSpokenVisualGuide + "\n")
		sys.WriteString("交稿前遮住场头、人物表和上一镜，单看本镜能否画清何时何地谁在做什么？按最终口播复核每一镜，时空错位就重写画面，跨时空就另起场次。\n")
	}
	sys.WriteString(`
最后注意：不要用 Markdown 代码块包裹整篇输出；不要输出「好的，以下是改写后的内容」之类寒暄。
在正文/剧本最后单独一行写 ` + "`---HANDOFF---`" + `，紧接着用 1–2 句话（≤80字）写出本章结尾的剧情衔接摘要（供下一章改写保持连贯）。`)

	var user strings.Builder
	if strings.TrimSpace(opts.prevHandoff) != "" {
		fmt.Fprintf(&user, "【上一章改写衔接摘要】\n%s\n\n", strings.TrimSpace(opts.prevHandoff))
	}
	fmt.Fprintf(&user, "【本集/本章标题】%s\n\n【原作内容】\n%s", title, origText)

	maxTok := 4096
	if targetRunes >= 2000 {
		maxTok = targetRunes * 2
	}
	switch effFormat {
	case "promo_script":
		// Spoken length excludes the visual directions, cast and scene headings.
		maxTok = max(maxTok, 2*targetRunes+140*promoShotTarget(targetRunes))
	case "script_md", "script_triangle":
		// Screenplay formats carry scene headers, cast cues and stage directions alongside dialogue.
		maxTok = max(maxTok, targetRunes*3)
	}
	if maxTok > 16384 {
		maxTok = 16384
	}

	chatReq := hostChatRequest{
		ModelRef:   strings.TrimSpace(opts.modelRef),
		Scene:      "article",
		Capability: "text",
		System:     sys.String(),
		Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
		JSONMode:   false,
		MaxTokens:  maxTok,
		OnDelta:    opts.onDelta,
	}
	var chatRes map[string]any
	var err error
	if opts.onDelta != nil {
		chatRes, err = s.executeHostChat(ctx, chatReq)
	} else {
		chatRes, err = s.executeHostChatWithJSONFallback(ctx, chatReq)
	}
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
		handoff = scriptStoryTail(bodyOut, effFormat)
	}
	if handoff == "" {
		handoff = makeSnippetLead(bodyOut, 65)
	}

	relPath := strings.TrimSpace(opts.knownRelPath)
	if relPath == "" {
		relPath = adaptationRelPathForSource(keys[0], title, 0)
		if len(keys) > 1 {
			relPath = path.Join("_合集", sanitizeNovelName(title, "合集")+".md")
		}
		if !opts.skipAdaptScan {
			// If an adaptation file already exists for this sourceKey, overwrite it in place.
			adaptMap, _ := scanAdaptationMap(projAbs, adaptation)
			if ex, ok := adaptMap[keys[0]]; ok && (len(keys) == 1 || len(ex.sourceChapters) == len(keys)) {
				relPath = ex.relPath
			}
		}
	}

	savedRel, err := writeAdaptationFile(projAbs, adaptation, relPath, title, bodyOut+"\n", keys[0], keys, handoff, effFormat, effPOV)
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
		Format         string   `json:"format"`
		NarrativePOV   string   `json:"narrativePov"`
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
	saved, err := writeAdaptationFile(projAbs, adaptation, relPath, body.Title, body.Content, body.SourceKey, srcs, body.HandoffSummary, body.Format, body.NarrativePOV)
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
	saved, err := writeAdaptationFile(projAbs, adaptation, relPath, title, "", body.SourceKeys[0], body.SourceKeys, "", "", "")
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "adaptationPath": saved, "title": title, "sourceChapters": body.SourceKeys}, nil
}

type rewriteOneReqBody struct {
	Dir            string                 `json:"dir"`
	Adaptation     string                 `json:"adaptation"`
	AdaptationPath string                 `json:"adaptationPath"`
	SourceKey      string                 `json:"sourceKey"`
	SourceChapters []string               `json:"sourceChapters"`
	Title          string                 `json:"title"`
	PrevHandoff    string                 `json:"prevHandoff"`
	ModelRef       string                 `json:"modelRef"`
	Recipe         *NovelAdaptationRecipe `json:"recipe,omitempty"`
}

func (s *Server) novelStudioRewriteOne(w http.ResponseWriter, r *http.Request) (any, error) {
	_ = w
	var body rewriteOneReqBody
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
		if err := saveAdaptationRecipe(projAbs, adaptation, *body.Recipe); err != nil {
			return nil, err
		}
	}
	started := time.Now()
	text, handoff, savedRel, err := s.executeSingleNovelRewriteOpts(r.Context(), singleRewriteOpts{
		projAbs:           projAbs,
		adaptation:        adaptation,
		sourceKey:         body.SourceKey,
		sourceChapters:    body.SourceChapters,
		customTitle:       body.Title,
		prevHandoff:       body.PrevHandoff,
		modelRef:          body.ModelRef,
		knownRelPath:      body.AdaptationPath,
		preloadedManifest: m,
	})
	if err != nil {
		return nil, bad("AI 改写失败：" + err.Error())
	}
	savedRec := loadAdaptationRecipe(projAbs, adaptation)
	effFmt := resolveEffectiveRewriteFormat(savedRec.Format, savedRec.FormatManual, getNovelRewriteSkill(savedRec.Preset))
	return map[string]any{
		"ok":               true,
		"adaptationPath":   savedRel,
		"adaptationText":   text,
		"adaptationFormat": effFmt,
		"handoffSummary":   handoff,
		"durationMs":       time.Since(started).Milliseconds(),
	}, nil
}

// novelStudioRewriteOneStream streams SSE delta events during single-chapter rewrite so the user
// sees text immediately (for streaming providers) and can abort mid-flight via AbortController (#677).
func (s *Server) novelStudioRewriteOneStream(w http.ResponseWriter, r *http.Request) {
	var body rewriteOneReqBody
	if err := decode(r, &body); err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	projAbs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	m, _ := loadNovelStudioManifest(projAbs)
	adaptation := firstStr(strings.TrimSpace(body.Adaptation), m.ActiveAdaptation, novelStudioDefaultAdaptation)
	if body.Recipe != nil && strings.TrimSpace(body.Recipe.Preset) != "" {
		if err := saveAdaptationRecipe(projAbs, adaptation, *body.Recipe); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	fl, _ := w.(http.Flusher)

	var writeMu sync.Mutex
	sendEvt := func(evt string, payload any) {
		raw, mErr := json.Marshal(payload)
		if mErr != nil {
			return
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		if r.Context().Err() != nil {
			return
		}
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", evt, raw)
		if fl != nil {
			fl.Flush()
		}
	}

	started := time.Now()
	text, handoff, savedRel, rErr := s.executeSingleNovelRewriteOpts(r.Context(), singleRewriteOpts{
		projAbs:           projAbs,
		adaptation:        adaptation,
		sourceKey:         body.SourceKey,
		sourceChapters:    body.SourceChapters,
		customTitle:       body.Title,
		prevHandoff:       body.PrevHandoff,
		modelRef:          body.ModelRef,
		knownRelPath:      body.AdaptationPath,
		preloadedManifest: m,
		onDelta: func(delta string) {
			if delta != "" {
				sendEvt("delta", map[string]string{"d": delta})
			}
		},
	})
	if rErr != nil {
		if r.Context().Err() == nil {
			sendEvt("error", map[string]string{"error": "AI 改写失败：" + rErr.Error()})
		}
		return
	}
	savedRec := loadAdaptationRecipe(projAbs, adaptation)
	effFmt := resolveEffectiveRewriteFormat(savedRec.Format, savedRec.FormatManual, getNovelRewriteSkill(savedRec.Preset))
	sendEvt("done", map[string]any{
		"ok":               true,
		"adaptationPath":   savedRel,
		"adaptationText":   text,
		"adaptationFormat": effFmt,
		"handoffSummary":   handoff,
		"durationMs":       time.Since(started).Milliseconds(),
	})
}

func (s *Server) novelStudioBatchRewriteStart(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir            string                 `json:"dir"`
		Adaptation     string                 `json:"adaptation"`
		ChapterKeys    []string               `json:"chapterKeys"`
		SkipExisting   bool                   `json:"skipExisting"`
		Concurrency    int                    `json:"concurrency"` // default 4; 1 = strict serial handoff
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
	concurrency := body.Concurrency
	if concurrency <= 0 {
		concurrency = 4
	}
	if concurrency > 6 {
		concurrency = 6
	}
	projAbs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	m, _ := loadNovelStudioManifest(projAbs)
	adaptation := firstStr(strings.TrimSpace(body.Adaptation), m.ActiveAdaptation, novelStudioDefaultAdaptation)
	if body.Recipe != nil && strings.TrimSpace(body.Recipe.Preset) != "" {
		if err := saveAdaptationRecipe(projAbs, adaptation, *body.Recipe); err != nil {
			return nil, err
		}
	}

	preloadedRec := loadAdaptationRecipe(projAbs, adaptation)
	skillRules, err := s.rewriteSkillRules(preloadedRec)
	if err != nil {
		return nil, err
	}
	preloadedChars := s.loadAssetKitCharacters(m.AssetKitID)
	adaptMap, _ := scanAdaptationMap(projAbs, adaptation)
	outline := loadNovelOutline(projAbs)

	type queueItem struct {
		key          string
		prevKey      string
		knownRelPath string
		handoff      string
	}
	var queue []queueItem
	prevHandoff := strings.TrimSpace(body.InitialHandoff)
	prevKey := ""
	for _, k := range body.ChapterKeys {
		ex, hasEx := adaptMap[k]
		if body.SkipExisting && hasEx {
			if ex.handoffSummary != "" {
				prevHandoff = ex.handoffSummary
			}
			prevKey = k
			continue
		}
		knownRel := ""
		if hasEx && len(ex.sourceChapters) <= 1 {
			knownRel = ex.relPath
		}
		queue = append(queue, queueItem{
			key:          k,
			prevKey:      prevKey,
			knownRelPath: knownRel,
			handoff:      prevHandoff,
		})
		prevKey = k
		// In concurrent mode, reset running handoff after passing initialHandoff to first queued item
		// so subsequent items synthesize continuity from their immediate predecessor's outline/tail.
		if concurrency > 1 {
			prevHandoff = ""
		}
	}
	if len(queue) == 0 {
		return nil, bad("所选章节均已有改写稿（如需重写请取消勾选「跳过已改写」）")
	}

	ctx, cancel := context.WithCancel(context.Background())
	batchStart := time.Now()
	now := batchStart.UTC().Format(time.RFC3339)
	job := &novelRewriteJob{
		ID:          "nrw_" + newShortID(),
		ProjectDir:  projAbs,
		Adaptation:  adaptation,
		Status:      "running",
		Total:       len(queue),
		Concurrency: concurrency,
		StartedAt:   now,
		UpdatedAt:   now,
		cancel:      cancel,
	}
	novelRewriteMu.Lock()
	novelRewriteJobs[job.ID] = job
	novelRewriteMu.Unlock()

	runOneWithRetry := func(qi queueItem, title, handoff string) (string, error) {
		_, nextH, _, rErr := s.executeSingleNovelRewriteOpts(ctx, singleRewriteOpts{
			projAbs:           projAbs,
			adaptation:        adaptation,
			sourceKey:         qi.key,
			sourceChapters:    []string{qi.key},
			customTitle:       title,
			prevHandoff:       handoff,
			modelRef:          body.ModelRef,
			knownRelPath:      qi.knownRelPath,
			preloadedRec:      &preloadedRec,
			preloadedManifest: m,
			skillRules:        skillRules,
			preloadedChars:    preloadedChars,
			charsLoaded:       true,
			skipAdaptScan:     true,
		})
		if rErr != nil && ctx.Err() == nil {
			// Single automatic retry for transient upstream rate limits / network blips.
			select {
			case <-time.After(800 * time.Millisecond):
			case <-ctx.Done():
				return "", rErr
			}
			_, nextH, _, rErr = s.executeSingleNovelRewriteOpts(ctx, singleRewriteOpts{
				projAbs:           projAbs,
				adaptation:        adaptation,
				sourceKey:         qi.key,
				sourceChapters:    []string{qi.key},
				customTitle:       title,
				prevHandoff:       handoff,
				modelRef:          body.ModelRef,
				knownRelPath:      qi.knownRelPath,
				preloadedRec:      &preloadedRec,
				preloadedManifest: m,
				skillRules:        skillRules,
				preloadedChars:    preloadedChars,
				charsLoaded:       true,
				skipAdaptScan:     true,
			})
		}
		return nextH, rErr
	}

	go func() {
		defer cancel()
		if concurrency == 1 {
			handoff := queue[0].handoff
			for _, qi := range queue {
				if ctx.Err() != nil {
					break
				}
				t, _, _, _, _, _ := readOriginalChapterText(projAbs, qi.key)
				novelRewriteMu.Lock()
				job.Active = 1
				job.CurrentKey = qi.key
				job.CurrentLbl = firstStr(t, qi.key)
				job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				novelRewriteMu.Unlock()

				nextH, rErr := runOneWithRetry(qi, t, handoff)
				novelRewriteMu.Lock()
				job.Active = 0
				if rErr != nil {
					job.Failed++
					job.LastError = rErr.Error()
				} else {
					job.Completed++
					if nextH != "" {
						handoff = nextH
					}
				}
				job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				novelRewriteMu.Unlock()
			}
		} else {
			sem := make(chan struct{}, concurrency)
			var wg sync.WaitGroup
			for _, qi := range queue {
				if ctx.Err() != nil {
					break
				}
				wg.Add(1)
				go func(item queueItem) {
					defer wg.Done()
					select {
					case sem <- struct{}{}:
						defer func() { <-sem }()
					case <-ctx.Done():
						return
					}
					if ctx.Err() != nil {
						return
					}
					t, _, _, _, _, _ := readOriginalChapterText(projAbs, item.key)
					lbl := firstStr(t, item.key)
					handoff := item.handoff
					if handoff == "" && item.prevKey != "" {
						if ex, ok := adaptMap[item.prevKey]; ok && ex.handoffSummary != "" {
							handoff = ex.handoffSummary
						} else {
							_, prevBody, _, _, _, _ := readOriginalChapterText(projAbs, item.prevKey)
							handoff = makeChapterTailHandoff(outline, item.prevKey, prevBody)
						}
					}

					novelRewriteMu.Lock()
					job.Active++
					job.CurrentKey = item.key
					if job.Active > 1 {
						job.CurrentLbl = fmt.Sprintf("并发 %d 章（含 %s）", job.Active, lbl)
					} else {
						job.CurrentLbl = lbl
					}
					job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
					novelRewriteMu.Unlock()

					_, rErr := runOneWithRetry(item, t, handoff)

					novelRewriteMu.Lock()
					job.Active--
					if rErr != nil {
						if ctx.Err() == nil {
							job.Failed++
							job.LastError = rErr.Error()
						}
					} else {
						job.Completed++
					}
					job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
					novelRewriteMu.Unlock()
				}(qi)
			}
			wg.Wait()
		}

		novelRewriteMu.Lock()
		job.Active = 0
		job.DurationMs = time.Since(batchStart).Milliseconds()
		if ctx.Err() != nil {
			job.Status = "stopped"
		} else if job.Status == "running" {
			if job.Failed > 0 && job.Completed == 0 {
				job.Status = "error"
			} else {
				job.Status = "done"
			}
		}
		job.CurrentKey = ""
		job.CurrentLbl = ""
		job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		novelRewriteMu.Unlock()
	}()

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
