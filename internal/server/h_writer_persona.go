package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/store"
)

func (s *Server) saveWriterPersonaDoc(w *WriterPersonaDoc) error {
	now := time.Now().Format(time.RFC3339)
	if w.CreatedAt == "" {
		w.CreatedAt = now
	}
	w.UpdatedAt = now
	w.CompiledMD = renderWriterSkillMD(w)
	raw, err := json.Marshal(w)
	if err != nil {
		return err
	}
	return s.DB.PutDoc(&store.Doc{
		Kind:      writerPersonaDocKind,
		ID:        w.ID,
		Name:      w.Name,
		Data:      raw,
		CreatedAt: w.CreatedAt,
		UpdatedAt: w.UpdatedAt,
	})
}

func (s *Server) loadWriterPersonaDoc(id string) (*WriterPersonaDoc, error) {
	d, err := s.DB.GetDoc(writerPersonaDocKind, strings.TrimSpace(id))
	if err != nil {
		return nil, notFound("未找到该写作分身")
	}
	var w WriterPersonaDoc
	if err := json.Unmarshal(d.Data, &w); err != nil {
		return nil, err
	}
	if w.ID == "" {
		w.ID = d.ID
	}
	return &w, nil
}

func (s *Server) syncWriterPersonaSkillFile(w *WriterPersonaDoc) {
	if w == nil || strings.TrimSpace(w.SkillID) == "" || strings.TrimSpace(w.CompiledMD) == "" {
		return
	}
	desc := fmt.Sprintf("写作分身「%s」（%s · v%d）", w.Name, firstStr(w.Platform, "general"), maxInt(1, w.Version))
	_, _ = s.skillsManager().InstallInline(w.SkillID, w.Name, desc, w.CompiledMD, "writer-distiller")
	s.Emit("skills", map[string]any{"action": "writer_persona_synced", "id": w.SkillID})
}

func (s *Server) listWriterSamplesFor(writerID string) []WriterSampleDoc {
	docs, err := s.DB.ListDocs(writerSampleDocKind, false)
	if err != nil {
		return nil
	}
	var out []WriterSampleDoc
	for _, d := range docs {
		var sm WriterSampleDoc
		if json.Unmarshal(d.Data, &sm) == nil && sm.WriterID == writerID {
			if sm.ID == "" {
				sm.ID = d.ID
			}
			out = append(out, sm)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

func (s *Server) refreshWriterSampleStats(w *WriterPersonaDoc) []WriterSampleDoc {
	samples := s.listWriterSamplesFor(w.ID)
	pos, neg := 0, 0
	var posMetrics []WriterStyleMetrics
	for _, sm := range samples {
		if sm.IsPositive {
			pos++
			if sm.Metrics.CharCount > 0 {
				posMetrics = append(posMetrics, sm.Metrics)
			}
		} else {
			neg++
		}
	}
	w.PositiveCount = pos
	w.NegativeCount = neg
	if len(posMetrics) > 0 {
		w.Metrics = AggregateWriterStylometry(posMetrics)
	}
	return samples
}

func maxWriterVersion(w *WriterPersonaDoc) int {
	mx := maxInt(1, w.Version)
	for _, v := range w.Versions {
		if v.Version > mx {
			mx = v.Version
		}
	}
	return mx
}

func pushWriterVersionSnapshot(w *WriterPersonaDoc, changelog string) {
	snap := WriterVersion{
		Version:      w.Version,
		CompiledAt:   time.Now().Format(time.RFC3339),
		Changelog:    changelog,
		VoiceSummary: w.VoiceSummary,
		ReaderStance: w.ReaderStance,
		Skeletons:    append([]WriterSkeleton(nil), w.Skeletons...),
		AntiPatterns: append([]string(nil), w.AntiPatterns...),
		BannedWords:  append([]string(nil), w.BannedWords...),
		CustomRules:  append([]string(nil), w.CustomRules...),
		Anchors:      append([]WriterAnchorExcerpt(nil), w.Anchors...),
		CompiledMD:   w.CompiledMD,
	}
	out := make([]WriterVersion, 0, len(w.Versions)+1)
	out = append(out, snap)
	for _, v := range w.Versions {
		if v.Version == snap.Version {
			continue
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version > out[j].Version })
	if len(out) > 15 {
		out = out[:15]
	}
	w.Versions = out
	w.LastChangelog = changelog
}

// GET /api/writers (#879)
func (s *Server) writersList(w http.ResponseWriter, r *http.Request) (any, error) {
	docs, err := s.DB.ListDocs(writerPersonaDocKind, false)
	if err != nil {
		return nil, err
	}
	items := make([]WriterPersonaDoc, 0, len(docs))
	for _, d := range docs {
		var wp WriterPersonaDoc
		if json.Unmarshal(d.Data, &wp) != nil {
			continue
		}
		if wp.ID == "" {
			wp.ID = d.ID
		}
		items = append(items, wp)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].UpdatedAt > items[j].UpdatedAt })
	return map[string]any{
		"items":     items,
		"templates": builtinWriterTemplates(),
	}, nil
}

// POST /api/writers (#879)
func (s *Server) writersCreate(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Name       string   `json:"name"`
		Platform   string   `json:"platform"`
		Bio        string   `json:"bio"`
		Audience   string   `json:"audience"`
		TemplateID string   `json:"templateId"`
		CustomRules []string `json:"customRules"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	id := "wr_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]

	var tpl *WriterBuiltinTemplate
	if tid := strings.TrimSpace(body.TemplateID); tid != "" {
		for _, t := range builtinWriterTemplates() {
			if t.ID == tid {
				cp := t
				tpl = &cp
				break
			}
		}
	}

	name := strings.TrimSpace(body.Name)
	if name == "" && tpl != nil {
		name = tpl.Name
	}
	if name == "" {
		return nil, bad("请填写写作分身名称")
	}

	slug := slugifyWriterName(name, id)
	skillID := "writer-" + slug

	wp := &WriterPersonaDoc{
		ID:          id,
		Slug:        slug,
		Name:        name,
		Platform:    firstStr(strings.TrimSpace(body.Platform), "wechat_article"),
		Bio:         strings.TrimSpace(body.Bio),
		Audience:    strings.TrimSpace(body.Audience),
		Version:     1,
		SkillID:     skillID,
		CustomRules: dedupeNonEmptyStrings(body.CustomRules),
		BannedWords: []string{"值得注意的是", "总而言之", "综上所述", "不仅如此", "赋能", "抓手", "闭环"},
	}

	if tpl != nil {
		wp.BuiltinTemplateID = tpl.ID
		if strings.TrimSpace(body.Platform) == "" {
			wp.Platform = tpl.Platform
		}
		if wp.Bio == "" {
			wp.Bio = tpl.Bio
		}
		if wp.Audience == "" {
			wp.Audience = tpl.Audience
		}
		wp.VoiceSummary = tpl.VoiceSummary
		wp.ReaderStance = tpl.ReaderStance
		wp.RhythmRules = append([]string(nil), tpl.RhythmRules...)
		wp.Skeletons = append([]WriterSkeleton(nil), tpl.Skeletons...)
		wp.Anchors = append([]WriterAnchorExcerpt(nil), tpl.Anchors...)
		wp.AntiPatterns = append([]string(nil), tpl.AntiPatterns...)
		wp.BannedWords = dedupeNonEmptyStrings(append(tpl.BannedWords, wp.BannedWords...))
		wp.Metrics = tpl.Metrics
	} else {
		wp.VoiceSummary = "自然克制、逻辑清晰、重具体细节与真实案例。"
		wp.ReaderStance = "平视读者交流，不端架子、不说空话。"
		wp.RhythmRules = []string{
			"开头 120 字直切具体问题或场景，严禁宏观背景套话",
			"长短句交替，关键判断单独成短句",
		}
		wp.AntiPatterns = []string{
			"禁止使用「值得注意的是 / 总而言之 / 综上所述」等 AI 套话",
			"禁止结尾强行上价值或空泛升华",
		}
	}

	wp.CompiledMD = renderWriterSkillMD(wp)
	pushWriterVersionSnapshot(wp, "初始化创建写作分身")
	if err := s.saveWriterPersonaDoc(wp); err != nil {
		return nil, err
	}
	s.syncWriterPersonaSkillFile(wp)
	return map[string]any{"ok": true, "writer": wp, "samples": []WriterSampleDoc{}}, nil
}

// GET /api/writers/{id} (#879)
func (s *Server) writersGet(w http.ResponseWriter, r *http.Request) (any, error) {
	wp, err := s.loadWriterPersonaDoc(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	samples := s.refreshWriterSampleStats(wp)
	return map[string]any{"writer": wp, "samples": samples}, nil
}

// PATCH /api/writers/{id} (#879)
func (s *Server) writersPatch(w http.ResponseWriter, r *http.Request) (any, error) {
	wp, err := s.loadWriterPersonaDoc(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		Name         *string                `json:"name"`
		Platform     *string                `json:"platform"`
		Bio          *string                `json:"bio"`
		Audience     *string                `json:"audience"`
		VoiceSummary *string                `json:"voiceSummary"`
		ReaderStance *string                `json:"readerStance"`
		RhythmRules  *[]string              `json:"rhythmRules"`
		Skeletons    *[]WriterSkeleton      `json:"skeletons"`
		Anchors      *[]WriterAnchorExcerpt `json:"anchors"`
		AntiPatterns    *[]string              `json:"antiPatterns"`
		BannedWords     *[]string              `json:"bannedWords"`
		CustomRules     *[]string              `json:"customRules"`
		BenchmarkTopics *[]string              `json:"benchmarkTopics"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if body.Name != nil && strings.TrimSpace(*body.Name) != "" {
		wp.Name = strings.TrimSpace(*body.Name)
	}
	if body.Platform != nil {
		wp.Platform = strings.TrimSpace(*body.Platform)
	}
	if body.Bio != nil {
		wp.Bio = strings.TrimSpace(*body.Bio)
	}
	if body.Audience != nil {
		wp.Audience = strings.TrimSpace(*body.Audience)
	}
	if body.VoiceSummary != nil {
		wp.VoiceSummary = strings.TrimSpace(*body.VoiceSummary)
	}
	if body.ReaderStance != nil {
		wp.ReaderStance = strings.TrimSpace(*body.ReaderStance)
	}
	if body.RhythmRules != nil {
		wp.RhythmRules = dedupeNonEmptyStrings(*body.RhythmRules)
	}
	if body.Skeletons != nil {
		wp.Skeletons = *body.Skeletons
	}
	if body.Anchors != nil {
		wp.Anchors = *body.Anchors
	}
	if body.AntiPatterns != nil {
		wp.AntiPatterns = dedupeNonEmptyStrings(*body.AntiPatterns)
	}
	if body.BannedWords != nil {
		wp.BannedWords = dedupeNonEmptyStrings(*body.BannedWords)
	}
	if body.CustomRules != nil {
		wp.CustomRules = dedupeNonEmptyStrings(*body.CustomRules)
	}
	if body.BenchmarkTopics != nil {
		wp.BenchmarkTopics = dedupeNonEmptyStrings(*body.BenchmarkTopics)
		if len(wp.BenchmarkTopics) > 8 {
			wp.BenchmarkTopics = wp.BenchmarkTopics[:8]
		}
	}

	if err := s.saveWriterPersonaDoc(wp); err != nil {
		return nil, err
	}
	s.syncWriterPersonaSkillFile(wp)
	return map[string]any{"ok": true, "writer": wp}, nil
}

// DELETE /api/writers/{id} (#879)
func (s *Server) writersDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	wp, err := s.loadWriterPersonaDoc(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	for _, sm := range s.listWriterSamplesFor(wp.ID) {
		_ = s.DB.DeleteDocHard(writerSampleDocKind, sm.ID)
	}
	if err := s.DB.DeleteDocHard(writerPersonaDocKind, wp.ID); err != nil {
		return nil, err
	}
	if wp.SkillID != "" {
		_ = s.skillsManager().Remove(wp.SkillID)
		s.Emit("skills", map[string]any{"action": "writer_persona_removed", "id": wp.SkillID})
	}
	return okv, nil
}

func extractWriterSampleExcerpt(raw string, maxRunes int) string {
	clean := cleanTextForStylometry(raw)
	paras := strings.Split(clean, "\n")
	for _, p := range paras {
		p = strings.TrimSpace(p)
		r := []rune(p)
		if len(r) >= 45 && len(r) <= maxRunes {
			return p
		}
	}
	r := []rune(clean)
	if len(r) > maxRunes {
		return strings.TrimSpace(string(r[:maxRunes])) + "…"
	}
	return clean
}

func (s *Server) extractWriterGeneCard(ctx context.Context, sample *WriterSampleDoc, modelRef string) WriterGeneCard {
	fallback := WriterGeneCard{
		OpeningHook:       extractWriterSampleExcerpt(sample.Content, 90),
		StructureSkeleton: fmt.Sprintf("%s（约 %d 段，均句 %.1f 字）", sample.Metrics.RhythmLabel, sample.Metrics.ParagraphCount, sample.Metrics.AvgSentenceLen),
		ReaderStance:      firstStr(sample.Metrics.VoiceLabel, "自然对话视角"),
		VoiceTraits:       strings.Join(sample.Metrics.TopTransitions, " / "),
		AnchorExcerpt:     extractWriterSampleExcerpt(sample.Content, 180),
		WhyVerdict:        strings.Join(sample.ReasonTags, "、"),
	}
	excerpt := sample.Content
	if r := []rune(excerpt); len(r) > 3600 {
		excerpt = string(r[:3600])
	}
	polarity := "正例（用户喜欢的代表作）"
	if !sample.IsPositive {
		polarity = "反例（用户讨厌的文风/反面教材）"
	}
	sys := `你是资深文学编辑与文风分析师。请严格输出纯 JSON，不要任何解释文字或代码块：
{"openingHook":"前150字的开场钩子手法","structureSkeleton":"论证或叙事骨架（用→连接3-4步）","readerStance":"作者与读者的站位关系","voiceTraits":"句式节奏、转折习惯、修辞特征","endingStyle":"收尾方式","anchorExcerpt":"摘录原文中最能代表该作者腔调的1段完整原话（80-180字，必须是原文原句不得改写）","whyVerdict":"一句话点出这篇样本最值得学习（或最该避开）的核心特征"}`
	user := fmt.Sprintf("样本类型：%s\n标题：%s\n用户标签：%s\n用户备注：%s\n客观统计：均句 %.1f 字、短句占比 %.0f%%、均段 %.0f 字、人称 %s\n\n正文：\n%s",
		polarity, sample.Title, strings.Join(sample.ReasonTags, "、"), sample.UserNote,
		sample.Metrics.AvgSentenceLen, sample.Metrics.ShortSentenceRatio*100, sample.Metrics.AvgParagraphLen, sample.Metrics.VoiceLabel, excerpt)

	res, err := s.executeHostChat(ctx, hostChatRequest{
		ModelRef:   strings.TrimSpace(modelRef),
		Scene:      "articleEdit",
		Capability: "text",
		JSONMode:   true,
		MaxTokens:  1200,
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user}},
	})
	if err != nil {
		return fallback
	}
	rawJSON := extractJSON(asString(res["text"]))
	var g WriterGeneCard
	if json.Unmarshal([]byte(rawJSON), &g) != nil || (g.OpeningHook == "" && g.VoiceTraits == "") {
		return fallback
	}
	if strings.TrimSpace(g.AnchorExcerpt) == "" {
		g.AnchorExcerpt = fallback.AnchorExcerpt
	}
	return g
}

// POST /api/writers/{id}/samples (#879)
func (s *Server) writersSampleAdd(w http.ResponseWriter, r *http.Request) (any, error) {
	wp, err := s.loadWriterPersonaDoc(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		IsPositive *bool    `json:"isPositive"`
		SourceType string   `json:"sourceType"` // vault | viral | url | text
		SourceID   string   `json:"sourceId"`   // vault relPath or viral doc ID
		SourceURL  string   `json:"sourceUrl"`
		Title      string   `json:"title"`
		Content    string   `json:"content"`
		ReasonTags []string `json:"reasonTags"`
		UserNote   string   `json:"userNote"`
		ModelRef   string   `json:"modelRef"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	isPos := true
	if body.IsPositive != nil {
		isPos = *body.IsPositive
	}
	srcType := strings.ToLower(strings.TrimSpace(body.SourceType))
	if srcType == "" {
		srcType = "text"
	}

	title := strings.TrimSpace(body.Title)
	content := strings.TrimSpace(body.Content)
	sourceURL := strings.TrimSpace(body.SourceURL)

	switch srcType {
	case "vault":
		vaultDir, vErr := s.activeArticleVaultDir()
		if vErr != nil {
			return nil, bad("当前未配置文章库目录")
		}
		absPath, normRel, pErr := resolveVaultMarkdownPath(vaultDir, body.SourceID, false)
		if pErr != nil {
			return nil, pErr
		}
		rawBytes, rErr := os.ReadFile(absPath)
		if rErr != nil {
			return nil, bad("读取文章库笔记失败")
		}
		content = strings.TrimSpace(string(rawBytes))
		if title == "" {
			title = strings.TrimSuffix(filepath.Base(normRel), filepath.Ext(normRel))
		}
		body.SourceID = normRel
	case "viral":
		d, dErr := s.DB.GetDoc(viralDocKind, strings.TrimSpace(body.SourceID))
		if dErr != nil {
			return nil, notFound("未找到对应的爆款库条目")
		}
		var vm map[string]any
		_ = json.Unmarshal(d.Data, &vm)
		if title == "" {
			title = firstStr(asString(vm["title"]), d.Name, "爆款样本")
		}
		if sourceURL == "" {
			sourceURL = asString(vm["sourceUrl"])
		}
		var parts []string
		for _, k := range []string{"transcriptClean", "transcript", "content", "rawText", "body", "note"} {
			if sVal := strings.TrimSpace(asString(vm[k])); sVal != "" {
				parts = append(parts, sVal)
				break
			}
		}
		if len(parts) > 0 {
			content = strings.Join(parts, "\n\n")
		}
	case "url":
		if sourceURL == "" {
			return nil, bad("请输入要抓取的文章链接")
		}
		fetchedText, extracted, fErr := s.fetchExternalURLContext(r.Context(), sourceURL)
		if fErr != nil {
			return nil, bad("抓取链接正文失败：" + fErr.Error())
		}
		if extracted != nil && title == "" {
			title = strings.TrimSpace(extracted.Title)
		}
		content = strings.TrimSpace(fetchedText)
	}

	if countMeaningfulRunes(content) < 40 {
		return nil, bad("样本正文内容过短（至少需要 40 个有效字符才能分析文风）")
	}
	if runes := []rune(content); len(runes) > 18000 {
		content = string(runes[:18000])
	}
	if title == "" {
		firstLine := strings.TrimSpace(strings.SplitN(cleanTextForStylometry(content), "\n", 2)[0])
		if r := []rune(firstLine); len(r) > 26 {
			firstLine = string(r[:26]) + "…"
		}
		title = firstStr(firstLine, "未命名样本")
	}

	metrics := ComputeWriterStylometry(content)
	existingSamples := s.refreshWriterSampleStats(wp)
	drift := ""
	if isPos && len(existingSamples) > 0 && wp.PositiveCount > 0 {
		drift = DetectWriterStyleDrift(wp.Metrics, metrics)
	}

	now := time.Now().Format(time.RFC3339)
	sample := &WriterSampleDoc{
		ID:           "wsm_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12],
		WriterID:     wp.ID,
		IsPositive:   isPos,
		SourceType:   srcType,
		SourceID:     strings.TrimSpace(body.SourceID),
		SourceURL:    sourceURL,
		Title:        title,
		Content:      content,
		ReasonTags:   dedupeNonEmptyStrings(body.ReasonTags),
		UserNote:     strings.TrimSpace(body.UserNote),
		Metrics:      metrics,
		DriftWarning: drift,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	sample.Gene = s.extractWriterGeneCard(r.Context(), sample, body.ModelRef)

	raw, err := json.Marshal(sample)
	if err != nil {
		return nil, err
	}
	if err := s.DB.PutDoc(&store.Doc{
		Kind:      writerSampleDocKind,
		ID:        sample.ID,
		Name:      sample.Title,
		Data:      raw,
		CreatedAt: now,
		UpdatedAt: now,
	}); err != nil {
		return nil, err
	}

	samples := s.refreshWriterSampleStats(wp)
	_ = s.saveWriterPersonaDoc(wp)
	return map[string]any{
		"ok":      true,
		"sample":  sample,
		"writer":  wp,
		"samples": samples,
	}, nil
}

// DELETE /api/writers/{id}/samples/{sampleId} (#879)
func (s *Server) writersSampleDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	wp, err := s.loadWriterPersonaDoc(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	sid := strings.TrimSpace(r.PathValue("sampleId"))
	if sid == "" {
		return nil, bad("缺少样本 ID")
	}
	_ = s.DB.DeleteDocHard(writerSampleDocKind, sid)
	samples := s.refreshWriterSampleStats(wp)
	_ = s.saveWriterPersonaDoc(wp)
	return map[string]any{"ok": true, "writer": wp, "samples": samples}, nil
}

// POST /api/writers/{id}/compile (#879)
func (s *Server) writersCompile(w http.ResponseWriter, r *http.Request) (any, error) {
	wp, err := s.loadWriterPersonaDoc(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		ModelRef string `json:"modelRef"`
	}
	_ = decode(r, &body)

	samples := s.refreshWriterSampleStats(wp)
	var posSamples, negSamples []WriterSampleDoc
	for _, sm := range samples {
		if sm.IsPositive {
			posSamples = append(posSamples, sm)
		} else {
			negSamples = append(negSamples, sm)
		}
	}
	if len(posSamples) == 0 && wp.BuiltinTemplateID == "" {
		return nil, bad("请至少喂入 1 篇正例代表作后再执行蒸馏编译")
	}

	var posBuf, negBuf strings.Builder
	for i, sm := range posSamples {
		if i >= 12 {
			break
		}
		posBuf.WriteString(fmt.Sprintf("【正例 %d】%s（均句 %.1f 字 / 短句 %.0f%% / 均段 %.0f 字 / %s）\n标签：%s\n开篇：%s\n骨架：%s\n语感：%s\n原句摘录：%s\n\n",
			i+1, sm.Title, sm.Metrics.AvgSentenceLen, sm.Metrics.ShortSentenceRatio*100, sm.Metrics.AvgParagraphLen, sm.Metrics.VoiceLabel,
			strings.Join(sm.ReasonTags, "、"), sm.Gene.OpeningHook, sm.Gene.StructureSkeleton, sm.Gene.VoiceTraits, sm.Gene.AnchorExcerpt))
	}
	for i, sm := range negSamples {
		if i >= 6 {
			break
		}
		negBuf.WriteString(fmt.Sprintf("【反例 %d】%s（标签：%s）\n问题特征：%s\nAI 套话命中：%s\n\n",
			i+1, sm.Title, strings.Join(sm.ReasonTags, "、"), firstStr(sm.Gene.WhyVerdict, sm.Gene.VoiceTraits), strings.Join(sm.Metrics.AISlopHits, "、")))
	}

	sys := `你是顶级出版总编与 AI Prompt 蒸馏工程师。根据创作者提供的正例代表作、反例样本与客观量化文风指标，提炼出一套可严格执行、零空话的写作分身配方 JSON（严格输出纯 JSON，不要任何解释文字）：
{
  "voiceSummary": "2句话精准概括该写手的核心语感与辨识度（禁用『简洁流畅、逻辑清晰』等空话）",
  "readerStance": "作者与读者的站位关系",
  "rhythmRules": ["3-5条具体可检验的节奏/开篇/收尾铁律，包含句长段长约束"],
  "skeletons": [{"id":"sk1","name":"骨架名","steps":"步骤1 → 步骤2 → 步骤3","bestFor":"适用题材"}],
  "anchors": [{"title":"范例标题","excerpt":"必须原样保留正例中的80-180字原话摘录","why":"1句话点出语感精髓"}],
  "antiPatterns": ["3-5条具体反模式红线"],
  "bannedWords": ["6-12个严禁出现的AI套话或与该风格冲突的词"],
  "changelog": "1句话总结本次蒸馏提炼的核心变化"
}`
	user := fmt.Sprintf("分身名称：%s\n平台定位：%s\n目标读者：%s\n用户自定义死命令：%s\n汇总量化文风指纹：均句 %.1f 字 · 短句占比 %.0f%% · 均段 %.0f 字 · 人称 %s · 节奏 %s · 高频转折词 %s\n\n=== 正例样本 ===\n%s\n=== 反例样本 ===\n%s",
		wp.Name, wp.Platform, wp.Audience, strings.Join(wp.CustomRules, "；"),
		wp.Metrics.AvgSentenceLen, wp.Metrics.ShortSentenceRatio*100, wp.Metrics.AvgParagraphLen, wp.Metrics.VoiceLabel, wp.Metrics.RhythmLabel, strings.Join(wp.Metrics.TopTransitions, "、"),
		posBuf.String(), firstStr(negBuf.String(), "（用户未提供反例，请结合常见中文 AI 腔反模式自动补充红线）"))

	var compiled struct {
		VoiceSummary string                `json:"voiceSummary"`
		ReaderStance string                `json:"readerStance"`
		RhythmRules  []string              `json:"rhythmRules"`
		Skeletons    []WriterSkeleton      `json:"skeletons"`
		Anchors      []WriterAnchorExcerpt `json:"anchors"`
		AntiPatterns []string              `json:"antiPatterns"`
		BannedWords  []string              `json:"bannedWords"`
		Changelog    string                `json:"changelog"`
	}

	degraded := false
	res, aiErr := s.executeHostChat(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "articleEdit",
		Capability: "text",
		JSONMode:   true,
		MaxTokens:  2600,
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user}},
	})
	if aiErr != nil || json.Unmarshal([]byte(extractJSON(asString(res["text"]))), &compiled) != nil || strings.TrimSpace(compiled.VoiceSummary) == "" {
		degraded = true
		// Deterministic local distillation fallback so offline/mock-free runs remain useful
		compiled.VoiceSummary = fmt.Sprintf("基于 %d 篇正例蒸馏：%s，%s（均句约 %.1f 字）。", len(posSamples), firstStr(wp.Metrics.VoiceLabel, "自然对话视角"), firstStr(wp.Metrics.RhythmLabel, "长短交错稳健"), wp.Metrics.AvgSentenceLen)
		compiled.ReaderStance = firstStr(wp.ReaderStance, "与读者平视交流，重细节与真实案例。")
		compiled.RhythmRules = []string{
			fmt.Sprintf("平均句长贴近 %.0f 字，短句占比维持在 %.0f%% 左右", wp.Metrics.AvgSentenceLen, wp.Metrics.ShortSentenceRatio*100),
			fmt.Sprintf("单段控制在 %.0f 字左右，避免大段密闭文字墙", wp.Metrics.AvgParagraphLen),
			"前 120 字直切具体事件或观点，禁用宏观铺垫套话",
		}
		compiled.AntiPatterns = []string{
			"禁止使用「值得注意的是 / 总而言之 / 综上所述」等 AI 腔过渡词",
			"禁止结尾强行上价值或空泛鸡汤升华",
		}
		compiled.BannedWords = []string{"值得注意的是", "总而言之", "综上所述", "不仅如此", "赋能", "抓手", "闭环", "是一把双刃剑"}
		for i, sm := range posSamples {
			if i >= 2 {
				break
			}
			compiled.Anchors = append(compiled.Anchors, WriterAnchorExcerpt{
				SampleID: sm.ID,
				Title:    sm.Title,
				Excerpt:  firstStr(sm.Gene.AnchorExcerpt, extractWriterSampleExcerpt(sm.Content, 160)),
				Why:      firstStr(sm.Gene.WhyVerdict, sm.Metrics.RhythmLabel),
			})
		}
		compiled.Changelog = fmt.Sprintf("基于 %d 篇正例与 %d 篇反例完成量化文风编译", len(posSamples), len(negSamples))
	}

	// Preserve current active version snapshot before allocating next version (maxVersion + 1) (#905)
	pushWriterVersionSnapshot(wp, firstStr(wp.LastChangelog, fmt.Sprintf("v%d 快照", maxInt(1, wp.Version))))
	wp.Version = maxWriterVersion(wp) + 1
	wp.VoiceSummary = strings.TrimSpace(compiled.VoiceSummary)
	if strings.TrimSpace(compiled.ReaderStance) != "" {
		wp.ReaderStance = strings.TrimSpace(compiled.ReaderStance)
	}
	if len(compiled.RhythmRules) > 0 {
		wp.RhythmRules = dedupeNonEmptyStrings(compiled.RhythmRules)
	}
	if len(compiled.Skeletons) > 0 {
		wp.Skeletons = compiled.Skeletons
	}
	if len(compiled.Anchors) > 0 {
		wp.Anchors = compiled.Anchors
	}
	if len(compiled.AntiPatterns) > 0 {
		wp.AntiPatterns = dedupeNonEmptyStrings(compiled.AntiPatterns)
	}
	if len(compiled.BannedWords) > 0 {
		wp.BannedWords = dedupeNonEmptyStrings(append(wp.BannedWords, compiled.BannedWords...))
	}
	wp.CompiledMD = renderWriterSkillMD(wp)
	pushWriterVersionSnapshot(wp, firstStr(strings.TrimSpace(compiled.Changelog), fmt.Sprintf("基于 %d 篇正例编译 v%d", len(posSamples), wp.Version)))

	if err := s.saveWriterPersonaDoc(wp); err != nil {
		return nil, err
	}
	s.syncWriterPersonaSkillFile(wp)
	return map[string]any{
		"ok":       true,
		"writer":   wp,
		"degraded": degraded,
	}, nil
}

// POST /api/writers/{id}/rollback (#879)
// POST /api/writers/{id}/rollback (#879, #905)
// Switches active version in-place without bumping version number or creating duplicate versions.
func (s *Server) writersRollback(w http.ResponseWriter, r *http.Request) (any, error) {
	wp, err := s.loadWriterPersonaDoc(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		Version int `json:"version"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if body.Version == wp.Version {
		return map[string]any{"ok": true, "writer": wp}, nil
	}
	var target *WriterVersion
	for i := range wp.Versions {
		if wp.Versions[i].Version == body.Version {
			cp := wp.Versions[i]
			target = &cp
			break
		}
	}
	if target == nil {
		return nil, notFound("未找到指定的历史版本")
	}
	// Preserve current active version's latest snapshot in-place before switching
	pushWriterVersionSnapshot(wp, firstStr(wp.LastChangelog, fmt.Sprintf("v%d 快照", maxInt(1, wp.Version))))

	wp.Version = target.Version
	wp.VoiceSummary = target.VoiceSummary
	wp.ReaderStance = target.ReaderStance
	wp.Skeletons = append([]WriterSkeleton(nil), target.Skeletons...)
	wp.AntiPatterns = append([]string(nil), target.AntiPatterns...)
	wp.BannedWords = append([]string(nil), target.BannedWords...)
	wp.CustomRules = append([]string(nil), target.CustomRules...)
	wp.Anchors = append([]WriterAnchorExcerpt(nil), target.Anchors...)
	wp.LastChangelog = firstStr(strings.TrimSpace(target.Changelog), fmt.Sprintf("v%d 风格快照", target.Version))
	wp.CompiledMD = renderWriterSkillMD(wp)

	if err := s.saveWriterPersonaDoc(wp); err != nil {
		return nil, err
	}
	s.syncWriterPersonaSkillFile(wp)
	return map[string]any{"ok": true, "writer": wp}, nil
}

// POST /api/writers/{id}/audition (#879, #892)
// Generates a ~300-word blind audition sample using the compiled SKILL.md (or a specified historical
// version for side-by-side A/B comparison) and runs 4D traffic-light audit.
func (s *Server) writersAudition(w http.ResponseWriter, r *http.Request) (any, error) {
	wp, err := s.loadWriterPersonaDoc(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		Topic    string `json:"topic"`
		Version  int    `json:"version"`
		ModelRef string `json:"modelRef"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	topic := strings.TrimSpace(body.Topic)
	if topic == "" {
		if len(wp.BenchmarkTopics) > 0 && strings.TrimSpace(wp.BenchmarkTopics[0]) != "" {
			topic = strings.TrimSpace(wp.BenchmarkTopics[0])
		} else {
			topic = "为什么越功能齐全的 AI 工具，普通人反而越容易用不起来"
		}
	}

	evalPersona := *wp
	usedVersion := maxInt(1, wp.Version)
	compiledMD := wp.CompiledMD
	if body.Version > 0 && body.Version != wp.Version {
		found := false
		for _, v := range wp.Versions {
			if v.Version == body.Version {
				found = true
				usedVersion = v.Version
				compiledMD = v.CompiledMD
				evalPersona.Version = v.Version
				if strings.TrimSpace(v.VoiceSummary) != "" {
					evalPersona.VoiceSummary = v.VoiceSummary
				}
				if len(v.BannedWords) > 0 {
					evalPersona.BannedWords = append([]string(nil), v.BannedWords...)
				}
				break
			}
		}
		if !found {
			return nil, notFound(fmt.Sprintf("未找到 v%d 历史版本快照", body.Version))
		}
	}
	if strings.TrimSpace(compiledMD) == "" {
		compiledMD = renderWriterSkillMD(&evalPersona)
	}

	sys := fmt.Sprintf("请你完全进入以下写作分身进行约 280-360 字的开篇试写。直接输出正文，不要加任何前言、解释或标题前缀，严格遵守其中的量化节奏、原生语感锚点与禁词红线。\n\n%s", compiledMD)
	res, aiErr := s.executeHostChat(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "articleEdit",
		Capability: "text",
		MaxTokens:  1200,
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: fmt.Sprintf("请就这个主题写一段 300 字左右的开篇正文：%s", topic)}},
	})
	if aiErr != nil {
		return nil, aiErr
	}
	sampleText := strings.TrimSpace(asString(res["text"]))
	if sampleText == "" {
		return nil, bad("试写结果为空，请重试")
	}
	lights, metrics := AuditWriterAuditionLocal(sampleText, &evalPersona)
	return map[string]any{
		"ok": true,
		"audition": WriterAuditionResult{
			Version:    usedVersion,
			Topic:      topic,
			SampleText: sampleText,
			Metrics:    metrics,
			Lights:     lights,
			Model:      asString(res["model"]),
		},
	}, nil
}

// POST /api/writers/{id}/calibrate (#879)
// Applies a 1-sentence natural-language critique to patch rules, bump version, and re-sync SKILL.md.
func (s *Server) writersCalibrate(w http.ResponseWriter, r *http.Request) (any, error) {
	wp, err := s.loadWriterPersonaDoc(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		Feedback   string `json:"feedback"`
		SampleText string `json:"sampleText"`
		ModelRef   string `json:"modelRef"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	fb := strings.TrimSpace(body.Feedback)
	if fb == "" {
		return nil, bad("请输入你的调教意见，例如「结尾别强行升华，短句再多一点」")
	}

	sys := `你是写作分身规则调教专家。用户刚刚看过该写手的 300 字试写样段并给出了一句反馈意见。请把用户的反馈精准转化为可执行的规则补丁，严格输出纯 JSON：
{"addCustomRule":"1条最精准的可执行铁律（直接祈使句）","addAntiPattern":"可选：1条新增反模式红线（无则留空）","addBannedWords":["可选：需要新增禁用的词"],"voiceAdjustment":"可选：更新后的核心语感总结（若无需改整体语感则留空）","changelog":"1句话概括这次调教改了什么"}`
	user := fmt.Sprintf("当前写手：%s\n当前语感：%s\n试写样段：\n%s\n\n用户调教意见：%s",
		wp.Name, wp.VoiceSummary, body.SampleText, fb)

	var patch struct {
		AddCustomRule   string   `json:"addCustomRule"`
		AddAntiPattern  string   `json:"addAntiPattern"`
		AddBannedWords  []string `json:"addBannedWords"`
		VoiceAdjustment string   `json:"voiceAdjustment"`
		Changelog       string   `json:"changelog"`
	}
	res, aiErr := s.executeHostChat(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "articleEdit",
		Capability: "text",
		JSONMode:   true,
		MaxTokens:  900,
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user}},
	})
	if aiErr != nil || json.Unmarshal([]byte(extractJSON(asString(res["text"]))), &patch) != nil {
		patch.AddCustomRule = fb
		patch.Changelog = "新增调教规则：" + fb
	}

	prevVersion := maxInt(1, wp.Version)
	prevVoice := wp.VoiceSummary
	prevRules := sliceToLowerSet(wp.CustomRules)
	prevAntis := sliceToLowerSet(wp.AntiPatterns)
	prevBanned := sliceToLowerSet(wp.BannedWords)
	pushWriterVersionSnapshot(wp, firstStr(wp.LastChangelog, fmt.Sprintf("v%d 快照", prevVersion)))

	if rRule := strings.TrimSpace(patch.AddCustomRule); rRule != "" {
		wp.CustomRules = dedupeNonEmptyStrings(append(wp.CustomRules, rRule))
	} else {
		wp.CustomRules = dedupeNonEmptyStrings(append(wp.CustomRules, fb))
	}
	if ap := strings.TrimSpace(patch.AddAntiPattern); ap != "" {
		wp.AntiPatterns = dedupeNonEmptyStrings(append(wp.AntiPatterns, ap))
	}
	if len(patch.AddBannedWords) > 0 {
		wp.BannedWords = dedupeNonEmptyStrings(append(wp.BannedWords, patch.AddBannedWords...))
	}
	if va := strings.TrimSpace(patch.VoiceAdjustment); va != "" {
		wp.VoiceSummary = va
	}

	addedRules := diffAddedStrings(prevRules, wp.CustomRules)
	addedAntis := diffAddedStrings(prevAntis, wp.AntiPatterns)
	addedBanned := diffAddedStrings(prevBanned, wp.BannedWords)

	wp.Version = maxWriterVersion(wp) + 1
	wp.CompiledMD = renderWriterSkillMD(wp)
	changelog := firstStr(strings.TrimSpace(patch.Changelog), "一句话调教："+fb)
	pushWriterVersionSnapshot(wp, changelog)

	if err := s.saveWriterPersonaDoc(wp); err != nil {
		return nil, err
	}
	s.syncWriterPersonaSkillFile(wp)
	return map[string]any{
		"ok":     true,
		"writer": wp,
		"ruleDiff": map[string]any{
			"prevVersion":       prevVersion,
			"nextVersion":       wp.Version,
			"changelog":         changelog,
			"voiceChanged":      wp.VoiceSummary != prevVoice,
			"prevVoiceSummary":  prevVoice,
			"nextVoiceSummary":  wp.VoiceSummary,
			"addedCustomRules":  addedRules,
			"addedAntiPatterns": addedAntis,
			"addedBannedWords":  addedBanned,
		},
	}, nil
}

func sliceToLowerSet(items []string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, s := range items {
		k := strings.ToLower(strings.TrimSpace(s))
		if k != "" {
			m[k] = true
		}
	}
	return m
}

func diffAddedStrings(prevSet map[string]bool, next []string) []string {
	var out []string
	for _, s := range next {
		tr := strings.TrimSpace(s)
		if tr == "" {
			continue
		}
		if !prevSet[strings.ToLower(tr)] {
			out = append(out, tr)
		}
	}
	return out
}

// POST /api/writers/ai-bootstrap (#895)
// AI-first zero-form writer creation from 1-sentence description, pasted representative text, or local article vault.
func (s *Server) writersAIBootstrap(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Hint       string `json:"hint"`
		SampleText string `json:"sampleText"`
		FromVault  bool   `json:"fromVault"`
		Platform   string `json:"platform"`
		ModelRef   string `json:"modelRef"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	hint := strings.TrimSpace(body.Hint)
	sampleText := strings.TrimSpace(body.SampleText)

	type vaultExcerpt struct {
		Rel     string
		Title   string
		Content string
	}
	var vaultDocs []vaultExcerpt
	if body.FromVault || (hint == "" && sampleText == "") {
		if vaultDir, vErr := s.activeArticleVaultDir(); vErr == nil && strings.TrimSpace(vaultDir) != "" {
			tree, _, _ := scanVaultTreeWithLimits(vaultDir, 5, 60, 0)
			var mdPaths []string
			var walk func(nodes []vaultNode)
			walk = func(nodes []vaultNode) {
				for _, nd := range nodes {
					if nd.Kind == "file" && nd.Path != "" {
						ext := strings.ToLower(filepath.Ext(nd.Path))
						if ext == ".md" || ext == ".markdown" {
							mdPaths = append(mdPaths, nd.Path)
						}
					} else if nd.Kind == "dir" && len(nd.Children) > 0 {
						walk(nd.Children)
					}
					if len(mdPaths) >= 12 {
						return
					}
				}
			}
			walk(tree)
			for _, rel := range mdPaths {
				absPath, normRel, pErr := resolveVaultMarkdownPath(vaultDir, rel, false)
				if pErr != nil {
					continue
				}
				raw, rErr := os.ReadFile(absPath)
				if rErr != nil {
					continue
				}
				txt := strings.TrimSpace(string(raw))
				if len([]rune(txt)) < 120 {
					continue
				}
				title := strings.TrimSuffix(filepath.Base(normRel), filepath.Ext(normRel))
				vaultDocs = append(vaultDocs, vaultExcerpt{
					Rel:     normRel,
					Title:   title,
					Content: firstNRunes(txt, 1400),
				})
				if len(vaultDocs) >= 3 {
					break
				}
			}
		}
	}

	if hint == "" && sampleText == "" && len(vaultDocs) == 0 {
		return nil, bad("请用一句话描述想要的写手文风、粘贴一段代表作，或先在本地文章库写入文章后再一键建档")
	}

	var user strings.Builder
	if hint != "" {
		user.WriteString("【用户一句话描述】\n" + hint + "\n\n")
	}
	if p := strings.TrimSpace(body.Platform); p != "" {
		user.WriteString("【指定主平台】" + p + "\n\n")
	}
	if sampleText != "" {
		user.WriteString("【用户粘贴的代表作参考】\n" + firstNRunes(sampleText, 2400) + "\n\n")
	}
	if len(vaultDocs) > 0 {
		user.WriteString(fmt.Sprintf("【用户本地文章库代表作节选（共 %d 篇）】\n", len(vaultDocs)))
		for i, vd := range vaultDocs {
			user.WriteString(fmt.Sprintf("--- 文章 %d：《%s》---\n%s\n\n", i+1, vd.Title, vd.Content))
		}
	}

	sys := `你是「手绘风」首席写作分身架构师。请根据用户的一句话需求、代表作节选或本地文章库，**零填表一次性生成**这位创作者专属的「专栏写手」分身档案与首批测试题。
严格只输出一个 JSON 对象，不要输出 Markdown 代码块：
{
  "name": "≤12字鲜明写手名",
  "platform": "wechat_article | xiaohongshu | x | video_script | general",
  "bio": "25-60字写手定位简介",
  "audience": "目标读者画像",
  "voiceSummary": "60-120字核心语感与行文气质定位（具体、反八股）",
  "readerStance": "写手与读者的站位关系（如平视同行/朋友夜聊）",
  "rhythmRules": ["3-4条可执行的节奏与句式规则"],
  "skeletons": [{"id": "sk_1", "name": "核心叙事骨架名", "steps": "步骤1 → 步骤2 → 步骤3", "bestFor": "适用题材"}],
  "antiPatterns": ["3-4条绝对禁止的写坏套路"],
  "bannedWords": ["4-8个必须禁用的AI套话词"],
  "customRules": ["1-3条具体硬约束"],
  "benchmarkTopics": ["3道贴合该写手定位的300字试写测试题"]
}`

	res, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "articleEdit",
		Capability: "text",
		JSONMode:   true,
		MaxTokens:  1600,
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
	})
	if err != nil {
		return nil, bad("AI 智能创建写手失败：" + err.Error())
	}

	var parsed struct {
		Name            string           `json:"name"`
		Platform        string           `json:"platform"`
		Bio             string           `json:"bio"`
		Audience        string           `json:"audience"`
		VoiceSummary    string           `json:"voiceSummary"`
		ReaderStance    string           `json:"readerStance"`
		RhythmRules     []string         `json:"rhythmRules"`
		Skeletons       []WriterSkeleton `json:"skeletons"`
		AntiPatterns    []string         `json:"antiPatterns"`
		BannedWords     []string         `json:"bannedWords"`
		CustomRules     []string         `json:"customRules"`
		BenchmarkTopics []string         `json:"benchmarkTopics"`
	}
	if err := unmarshalLooseJSON(strings.TrimSpace(asString(res["text"])), &parsed); err != nil {
		return nil, bad("AI 返回的写手配置解析失败，请重试")
	}

	id := "wr_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	now := time.Now().UTC().Format(time.RFC3339)
	name := firstStr(strings.TrimSpace(parsed.Name), "我的专属写手")
	slug := slugifyWriterName(name, id)
	wp := &WriterPersonaDoc{
		ID:              id,
		Slug:            slug,
		SkillID:         "writer-" + slug,
		Name:            name,
		Platform:        firstStr(strings.TrimSpace(body.Platform), strings.TrimSpace(parsed.Platform), "wechat_article"),
		Bio:             strings.TrimSpace(parsed.Bio),
		Audience:        strings.TrimSpace(parsed.Audience),
		VoiceSummary:    strings.TrimSpace(parsed.VoiceSummary),
		ReaderStance:    strings.TrimSpace(parsed.ReaderStance),
		RhythmRules:     dedupeNonEmptyStrings(parsed.RhythmRules),
		Skeletons:       parsed.Skeletons,
		AntiPatterns:    dedupeNonEmptyStrings(parsed.AntiPatterns),
		BannedWords:     dedupeNonEmptyStrings(parsed.BannedWords),
		CustomRules:     dedupeNonEmptyStrings(parsed.CustomRules),
		BenchmarkTopics: dedupeNonEmptyStrings(parsed.BenchmarkTopics),
		Version:         1,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	saveBootSample := func(sm WriterSampleDoc) bool {
		raw, err := json.Marshal(sm)
		if err != nil {
			return false
		}
		return s.DB.PutDoc(&store.Doc{
			Kind:      writerSampleDocKind,
			ID:        sm.ID,
			Name:      sm.Title,
			Data:      raw,
			CreatedAt: now,
			UpdatedAt: now,
		}) == nil
	}

	// Auto-attach pasted sample or scanned vault articles as initial positive samples
	importedCount := 0
	if len([]rune(sampleText)) >= 40 {
		sm := WriterSampleDoc{
			ID:         "ws_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12],
			WriterID:   wp.ID,
			IsPositive: true,
			SourceType: "text",
			Title:      firstNRunes(strings.Split(sampleText, "\n")[0], 32),
			Content:    firstNRunes(sampleText, 12000),
			ReasonTags: []string{"AI 建档代表作"},
			Metrics:    ComputeWriterStylometry(sampleText),
			CreatedAt:  now,
		}
		if saveBootSample(sm) {
			importedCount++
		}
	}
	for _, vd := range vaultDocs {
		sm := WriterSampleDoc{
			ID:         "ws_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12],
			WriterID:   wp.ID,
			IsPositive: true,
			SourceType: "vault",
			SourceID:   vd.Rel,
			Title:      vd.Title,
			Content:    vd.Content,
			ReasonTags: []string{"本地文章库自动导入"},
			Metrics:    ComputeWriterStylometry(vd.Content),
			CreatedAt:  now,
		}
		if saveBootSample(sm) {
			importedCount++
		}
	}

	s.refreshWriterSampleStats(wp)
	wp.CompiledMD = renderWriterSkillMD(wp)
	pushWriterVersionSnapshot(wp, func() string {
		if importedCount > 0 {
			return fmt.Sprintf("AI 智能建档生成（自动导入 %d 篇代表作）", importedCount)
		}
		return "AI 一句话智能建档生成"
	}())
	if err := s.saveWriterPersonaDoc(wp); err != nil {
		return nil, err
	}
	s.syncWriterPersonaSkillFile(wp)
	return map[string]any{
		"ok":            true,
		"writer":        wp,
		"importedCount": importedCount,
	}, nil
}

// POST /api/writers/{id}/ai-benchmarks (#895)
// Generates 3 tailored 300-word audition benchmark topics for sandbox A/B debugging.
func (s *Server) writersAIBenchmarks(w http.ResponseWriter, r *http.Request) (any, error) {
	wp, err := s.loadWriterPersonaDoc(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		ModelRef string `json:"modelRef"`
	}
	_ = decode(r, &body)

	sys := `你是写作分身出题官。请根据这位专栏写手的定位、平台、目标读者与核心语感，生成 3 道最能检验其文风、短句节奏与去 AI 味能力的「300 字盲测试写题」（每题 14~34 字，具体有冲突感，避免泛泛而谈）。
严格只输出一个 JSON 对象，不要输出 Markdown 代码块：
{"benchmarks": ["试写题1", "试写题2", "试写题3"]}`

	user := fmt.Sprintf("写手名：%s\n平台：%s\n定位简介：%s\n目标读者：%s\n核心语感：%s\n",
		wp.Name, wp.Platform, wp.Bio, wp.Audience, firstNRunes(wp.VoiceSummary, 200))

	res, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "articleEdit",
		Capability: "text",
		JSONMode:   true,
		MaxTokens:  600,
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user}},
	})
	if err != nil {
		return nil, bad("AI 生成测试题失败：" + err.Error())
	}
	var parsed struct {
		Benchmarks []string `json:"benchmarks"`
	}
	if err := unmarshalLooseJSON(strings.TrimSpace(asString(res["text"])), &parsed); err != nil {
		return nil, bad("AI 返回的测试题解析失败，请重试")
	}
	bms := dedupeNonEmptyStrings(parsed.Benchmarks)
	if len(bms) == 0 {
		return nil, bad("AI 未生成有效测试题，请重试")
	}
	if len(bms) > 6 {
		bms = bms[:6]
	}
	wp.BenchmarkTopics = bms
	if err := s.saveWriterPersonaDoc(wp); err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":         true,
		"writer":     wp,
		"benchmarks": bms,
	}, nil
}
