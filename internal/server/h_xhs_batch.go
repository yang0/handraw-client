package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

func (s *Server) xhsBatch() *XHSBatchRunner {
	if s.XHSBatch == nil {
		s.XHSBatch = newXHSBatchRunner(s)
	}
	return s.XHSBatch
}

// ---------- Personas ----------

func (s *Server) canvasPersonaList(w http.ResponseWriter, r *http.Request) (any, error) {
	items := builtinPersonaPresets()
	if s.DB != nil {
		s.EnsureAssetKitsMigrated()
		s.assetKitMu.Lock()
		kits := s.listAssetKitsUnlocked()
		s.assetKitMu.Unlock()
		for _, k := range kits {
			if k.Persona == nil {
				continue
			}
			p := *k.Persona
			p.ID = k.ID
			p.Builtin = false
			if strings.TrimSpace(p.DefaultStyle) == "" && strings.TrimSpace(k.DefaultStyleID) != "" {
				p.DefaultStyle = k.DefaultStyleID
			}
			items = append(items, p)
		}
	}
	return map[string]any{"items": items}, nil
}

func (s *Server) canvasPersonaSave(w http.ResponseWriter, r *http.Request) (any, error) {
	var p PersonaProfile
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	p.Name = strings.TrimSpace(p.Name)
	p.Niche = strings.TrimSpace(p.Niche)
	if p.Name == "" && p.Niche == "" {
		return nil, bad("请填写博主名称或身份定位")
	}
	rawID := strings.TrimSpace(p.ID)
	if strings.HasPrefix(rawID, "preset_") && p.Niche != "" {
		for _, bp := range builtinPersonaPresets() {
			if bp.ID == rawID && p.Name == bp.Name && p.Niche != bp.Niche {
				p.Name = firstNRunes(p.Niche, 30)
				break
			}
		}
	}
	if p.Name == "" {
		p.Name = firstNRunes(p.Niche, 30)
	}
	p.Builtin = false
	p.IPDescription = strings.TrimSpace(p.IPDescription)
	p.IPRefMode = NormalizeIPRefMode(p.IPRefMode)
	p.RefSpecs = cleanPersonaRefSpecs(p.RefSpecs, p.IPDescription)
	p.DefaultImageCount = clampBatchImageCount(p.DefaultImageCount, 6)
	p.StylePool = cleanStylePool(p.StylePool)
	if strings.TrimSpace(p.DefaultRatio) == "" {
		p.DefaultRatio = "3:4"
	}
	s.EnsureAssetKitsMigrated()
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	var kit *AssetKit
	if rawID != "" && !strings.HasPrefix(rawID, "preset_") && rawID != "__custom__" {
		if existing, err := s.loadAssetKitDocUnlocked(rawID); err == nil && existing != nil {
			kit = existing
		}
	}
	if kit == nil {
		if rawID == "" || strings.HasPrefix(rawID, "preset_") || rawID == "__custom__" {
			rawID = "pers_" + newShortID()
		}
		kit = &AssetKit{ID: rawID, Name: p.Name}
	}
	p.ID = kit.ID
	if !kit.IsDefaultInbox && strings.TrimSpace(kit.Name) == "" {
		kit.Name = p.Name
	}
	if strings.TrimSpace(p.DefaultStyle) != "" && strings.TrimSpace(kit.DefaultStyleID) == "" {
		kit.DefaultStyleID = strings.TrimSpace(p.DefaultStyle)
	}
	if strings.TrimSpace(p.Niche) != "" && strings.TrimSpace(kit.Summary) == "" {
		kit.Summary = strings.TrimSpace(p.Niche)
	}
	pCopy := p
	kit.Persona = &pCopy
	saved, err := s.saveAssetKitDocUnlocked(kit)
	if err != nil {
		return nil, err
	}
	p.ID = saved.ID
	return map[string]any{"persona": p, "kit": saved}, nil
}

func (s *Server) canvasPersonaDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" || strings.HasPrefix(id, "preset_") {
		return nil, bad("内置预设身份不可删除")
	}
	s.EnsureAssetKitsMigrated()
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	kit, err := s.loadAssetKitDocUnlocked(id)
	if err != nil {
		return map[string]any{"ok": true}, nil
	}
	kit.Persona = nil
	isEmpty := !kit.IsDefaultInbox && len(kit.Characters) == 0 && len(kit.Props) == 0 && len(kit.Scenes) == 0 && len(kit.Refs) == 0 && len(kit.Prompts) == 0
	if isEmpty {
		if err := s.DB.DeleteDocHard(assetKitDocKind, id); err != nil {
			return nil, err
		}
	} else {
		if _, err := s.saveAssetKitDocUnlocked(kit); err != nil {
			return nil, err
		}
	}
	return map[string]any{"ok": true}, nil
}

// ---------- AI Batch Topic Generation & File Import/Export ----------

func (s *Server) canvasTopicsGenerate(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Persona           PersonaProfile `json:"persona"`
		Count             int            `json:"count"`
		DefaultImageCount int            `json:"defaultImageCount"`
		Direction         string         `json:"direction"`
		AvoidTopics       []string       `json:"avoidTopics"`
		ModelRef          string         `json:"modelRef"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	count := req.Count
	if count <= 0 {
		count = 6
	}
	if count > 30 {
		count = 30
	}
	defImages := clampBatchImageCount(req.DefaultImageCount, clampBatchImageCount(req.Persona.DefaultImageCount, 6))
	niche := firstStr(strings.TrimSpace(req.Persona.Niche), strings.TrimSpace(req.Persona.Name))
	if niche == "" && strings.TrimSpace(req.Direction) == "" {
		return nil, bad("请先填写博主身份定位或本批选题方向")
	}

	sysPrompt := fmt.Sprintf(`你是资深小红书内容策划主编，擅长帮垂直博主规划高收藏、高互动、可直接做多图干货笔记的爆款选题。
请严格遵循以下要求：
1. 生成 %d 条差异化、具体可执行的小红书选题，切忌空泛大标题或重复同质化。
2. 每条选题附带：
   - topic：完整清晰的选题标题/主题（12~28字，包含具体人群/场景/数字/痛点之一）
   - angle：15~30字切入角度或核心钩子
   - imageCount：建议配图张数（1~12之间的整数，围绕默认 %d 张按信息量灵活微调，如 4/5/6/8 张）
3. 去 AI 套话，禁止「赋能」「一站式」「解锁」「干货满满」等空洞词。
4. 严格只输出一个 JSON 对象，不要包含 Markdown 代码块或任何解释：
{"topics":[{"topic":"选题标题","angle":"切入角度","imageCount":%d}]}`, count, defImages, defImages)

	var user strings.Builder
	if niche != "" {
		user.WriteString("【博主身份】" + niche + "\n")
	}
	if strings.TrimSpace(req.Persona.Audience) != "" {
		user.WriteString("【目标受众】" + strings.TrimSpace(req.Persona.Audience) + "\n")
	}
	if strings.TrimSpace(req.Persona.Tone) != "" {
		user.WriteString("【内容口吻】" + strings.TrimSpace(req.Persona.Tone) + "\n")
	}
	if strings.TrimSpace(req.Persona.Pillars) != "" {
		user.WriteString("【核心内容方向】" + strings.TrimSpace(req.Persona.Pillars) + "\n")
	}
	if strings.TrimSpace(req.Persona.Taboos) != "" {
		user.WriteString("【避雷/禁忌】" + strings.TrimSpace(req.Persona.Taboos) + "\n")
	}
	if dir := strings.TrimSpace(req.Direction); dir != "" {
		user.WriteString("【本批重点方向/热点】" + dir + "\n")
	}
	user.WriteString(fmt.Sprintf("【需要数量】%d 条选题（默认每篇约 %d 张图）\n", count, defImages))
	if len(req.AvoidTopics) > 0 {
		user.WriteString("\n【已有选题（请勿重复，输出全新角度）】\n")
		for i, av := range req.AvoidTopics {
			if i >= 30 {
				break
			}
			if tr := strings.TrimSpace(av); tr != "" {
				user.WriteString("- " + tr + "\n")
			}
		}
	}

	chatRes, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(req.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sysPrompt,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
		JSONMode:   true,
	})
	if err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(asString(chatRes["text"]))
	var parsed struct {
		Topics []struct {
			Topic      string `json:"topic"`
			Title      string `json:"title"`
			Angle      string `json:"angle"`
			ImageCount int    `json:"imageCount"`
		} `json:"topics"`
	}
	cand := stripJSONCandidate(raw)
	if err := json.Unmarshal([]byte(cand), &parsed); err != nil {
		// Graceful line-by-line fallback if the text model returns plain lines.
		fallbackItems, _ := ParseTopicsText(raw, defImages)
		for _, fi := range fallbackItems {
			parsed.Topics = append(parsed.Topics, struct {
				Topic      string `json:"topic"`
				Title      string `json:"title"`
				Angle      string `json:"angle"`
				ImageCount int    `json:"imageCount"`
			}{Topic: fi.Topic, ImageCount: fi.ImageCount})
		}
	}

	seen := map[string]bool{}
	for _, av := range req.AvoidTopics {
		if k := topicNormKey(av); k != "" {
			seen[k] = true
		}
	}
	var out []BatchTopicItem
	for _, tp := range parsed.Topics {
		title := strings.TrimSpace(firstStr(tp.Topic, tp.Title))
		if title == "" {
			continue
		}
		key := topicNormKey(title)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, BatchTopicItem{
			ID:         "tp_" + newShortID(),
			Index:      len(out),
			Topic:      title,
			Angle:      strings.TrimSpace(tp.Angle),
			ImageCount: clampBatchImageCount(tp.ImageCount, defImages),
			Enabled:    true,
			Status:     "pending",
		})
		if len(out) >= count {
			break
		}
	}
	if len(out) == 0 {
		return nil, bad("AI 未返回有效选题，请重试或补充博主身份描述")
	}
	return attachChatMeta(map[string]any{
		"ok":    true,
		"items": out,
	}, chatRes), nil
}

func defaultTopicsDir() string {
	return filepath.Join(settings.Get().WorksDir, "topics")
}

func (s *Server) canvasTopicsExportFile(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		PersonaLabel  string           `json:"personaLabel"`
		DefaultCount  int              `json:"defaultCount"`
		StyleStrategy string           `json:"styleStrategy"`
		Items         []BatchTopicItem `json:"items"`
		Dir           string           `json:"dir"`
		Filename      string           `json:"filename"`
		Reveal        bool             `json:"reveal"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.Items) == 0 {
		return nil, bad("没有可保存的选题条目")
	}
	content := FormatTopicsText(req.PersonaLabel, req.DefaultCount, req.StyleStrategy, req.Items)

	dir := strings.TrimSpace(req.Dir)
	if dir == "" {
		dir = defaultTopicsDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	name := sanitizeName(strings.TrimSuffix(strings.TrimSpace(req.Filename), filepath.Ext(strings.TrimSpace(req.Filename))))
	if name == "" {
		base := sanitizeName(firstNRunes(firstStr(req.PersonaLabel, "小红书选题"), 20))
		if base == "" {
			base = "小红书选题"
		}
		name = base + "_" + newShortID()[:6]
	}
	target := filepath.Join(dir, name+".txt")
	if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
		return nil, err
	}
	if req.Reveal && s.Host != nil {
		_ = s.Host.OpenPath(dir)
	}
	return map[string]any{
		"ok":      true,
		"path":    target,
		"dir":     dir,
		"count":   len(req.Items),
		"content": content,
	}, nil
}

func (s *Server) canvasTopicsImportFile(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Content      string `json:"content"`
		Path         string `json:"path"`
		DefaultCount int    `json:"defaultCount"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	raw := req.Content
	resolvedPath := strings.TrimSpace(req.Path)
	if strings.TrimSpace(raw) == "" && resolvedPath != "" {
		b, err := os.ReadFile(resolvedPath)
		if err != nil {
			return nil, bad("读取选题文件失败：" + err.Error())
		}
		raw = string(b)
	}
	if strings.TrimSpace(raw) == "" {
		return nil, bad("选题文件内容为空")
	}
	items, meta := ParseTopicsText(raw, req.DefaultCount)
	if len(items) == 0 {
		return nil, bad("文件中未解析出有效选题行（每行一个主题，可用 | 分隔图片张数）")
	}
	return map[string]any{
		"ok":    true,
		"items": items,
		"meta":  meta,
		"path":  resolvedPath,
	}, nil
}

// ---------- Batch Runner Endpoints ----------

func (s *Server) canvasBatchList(w http.ResponseWriter, r *http.Request) (any, error) {
	recoverableOnly := r.URL.Query().Get("recoverable") == "1"
	docs, err := s.DB.ListDocs(xhsBatchDocKind, false)
	if err != nil {
		return nil, err
	}
	runner := s.xhsBatch()
	items := []map[string]any{}
	for _, doc := range docs {
		var b XHSBatchDoc
		if json.Unmarshal(doc.Data, &b) != nil {
			continue
		}
		b.ID = doc.ID
		b.UpdatedAt = doc.UpdatedAt
		normalizeBatchDoc(&b)
		if recoverableOnly {
			switch b.Status {
			case "paused", "paused_canary", "paused_plan_review", "paused_error", "paused_recovered":
			default:
				continue
			}
		}
		items = append(items, runner.summaryView(&b))
	}
	sort.Slice(items, func(i, j int) bool {
		bi := items[i]["batch"].(*XHSBatchDoc)
		bj := items[j]["batch"].(*XHSBatchDoc)
		return bi.UpdatedAt > bj.UpdatedAt
	})
	return map[string]any{"items": items}, nil
}

func (s *Server) canvasBatchGet(w http.ResponseWriter, r *http.Request) (any, error) {
	runner := s.xhsBatch()
	b, err := runner.loadDoc(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	runs := map[string]any{}
	images := map[string]store.Image{}
	posts := map[string]any{}
	loadRunInto := func(rid string) {
		if rid == "" {
			return
		}
		if _, exists := runs[rid]; exists {
			return
		}
		if run, err := s.DB.GetRun(rid); err == nil {
			imgs, _ := s.DB.Images(rid)
			run.Images = imgs
			runs[rid] = run
			for _, im := range imgs {
				images[im.ID] = im
			}
		}
	}
	for _, it := range b.Items {
		loadRunInto(it.RunID)
		for _, sl := range it.PlanSlides {
			if sl.ImageRunID != "" {
				loadRunInto(sl.ImageRunID)
			}
			if sl.ImageID != "" {
				if _, ok := images[sl.ImageID]; !ok {
					if im, err := s.DB.GetImage(sl.ImageID); err == nil {
						images[im.ID] = im
					}
				}
			}
		}
		if it.PostID != "" {
			if doc, pd, err := s.loadPost(it.PostID); err == nil {
				posts[it.PostID] = s.postViewOf(doc, pd)
			}
		}
	}
	res := runner.summaryView(b)
	res["runs"] = runs
	res["images"] = images
	res["posts"] = posts
	res["running"] = runner.isRunning(b.ID)
	return res, nil
}

func (s *Server) canvasBatchStart(w http.ResponseWriter, r *http.Request) (any, error) {
	var doc XHSBatchDoc
	if err := decode(r, &doc); err != nil {
		return nil, err
	}
	runner := s.xhsBatch()
	started, err := runner.Start(doc)
	if err != nil {
		return nil, err
	}
	return runner.summaryView(started), nil
}

func (s *Server) canvasBatchAutopilot(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Count          int                   `json:"count"`
		Batch          XHSBatchDoc           `json:"batch"`
		NovelAutopilot *NovelAutopilotConfig `json:"novelAutopilot"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.NovelAutopilot != nil {
		req.Batch.NovelAutopilot = req.NovelAutopilot
	}
	count := req.Count
	if count <= 0 {
		count = 10
	}
	runner := s.xhsBatch()
	started, err := runner.StartAutopilot(req.Batch, count)
	if err != nil {
		return nil, err
	}
	return runner.summaryView(started), nil
}

func (s *Server) canvasBatchPause(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Reason string `json:"reason"`
	}
	_ = decode(r, &body)
	runner := s.xhsBatch()
	b, err := runner.Pause(r.PathValue("id"), body.Reason)
	if err != nil {
		return nil, err
	}
	return runner.summaryView(b), nil
}

func (s *Server) canvasBatchResume(w http.ResponseWriter, r *http.Request) (any, error) {
	runner := s.xhsBatch()
	b, err := runner.Resume(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	return runner.summaryView(b), nil
}

func (s *Server) canvasBatchCancel(w http.ResponseWriter, r *http.Request) (any, error) {
	runner := s.xhsBatch()
	b, err := runner.Cancel(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	return runner.summaryView(b), nil
}

func (s *Server) canvasBatchPatchItems(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	var req struct {
		Items          []BatchTopicItem   `json:"items"`
		Merge          bool               `json:"merge"`
		WorkflowKind         *string               `json:"workflowKind"`
		FormatStrategy       *string               `json:"formatStrategy"`
		CustomLayoutStrategy *CustomLayoutStrategy `json:"customLayoutStrategy"`
		StoryboardStrategy   *StoryboardStrategy   `json:"storyboardStrategy"`
		NovelBible           *NovelBible           `json:"novelBible"`
		Persona        *PersonaProfile    `json:"persona"`
		GateMode       *string            `json:"gateMode"`
		StyleStrategy *string            `json:"styleStrategy"`
		StylePool     *[]string          `json:"stylePool"`
		OnError       *string            `json:"onError"`
		VisualConfig   *BatchVisualConfig    `json:"visualConfig"`
		CopyConfig     *BatchCopyConfig      `json:"copyConfig"`
		PlanSkillIDs   *[]string             `json:"planSkillIds"`
		NovelAutopilot *NovelAutopilotConfig `json:"novelAutopilot"`
		TopicFilePath  *string               `json:"topicFilePath"`
		ApplyToFailed bool               `json:"applyToFailed"`
		NovelStyle    string             `json:"novelStyle"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	runner := s.xhsBatch()
	runner.mu.Lock()
	b, err := runner.loadDoc(id)
	if err != nil {
		runner.mu.Unlock()
		return nil, err
	}
	// A deliberate style switch on the cast node also governs redraws of
	// existing chapters. Keep the plans, manual prompts and all image links.
	if style := strings.TrimSpace(req.NovelStyle); style != "" {
		if b.WorkflowKind != WorkflowKindNovelPromo || b.Status == "running" || runner.active[id] != nil || runner.singleOps[id] > 0 {
			runner.mu.Unlock()
			return nil, conflict("请在漫画分镜任务结束后再切换画风")
		}
		b.VisualConfig.Style1, b.Persona.DefaultStyle = style, style
		b.StyleStrategy, b.StylePool = StyleStrategySingle, nil
		if b.NovelBible != nil {
			b.NovelBible.Style = style
		}
		for i := range b.Items {
			it := &b.Items[i]
			it.StyleOverride, it.ResolvedStyle, it.StyleReason = "", style, "跟随画风与角色"
		}
	}
	prevStrategy := b.StyleStrategy
	prevPool := strings.Join(cleanStylePool(b.StylePool), ",")
	prevStyle1 := strings.TrimSpace(b.VisualConfig.Style1)
	prevStyle2 := strings.TrimSpace(b.VisualConfig.Style2)
	prevModelRef := strings.TrimSpace(b.VisualConfig.ModelRef)
	prevLayout := strings.TrimSpace(b.VisualConfig.Layout)
	prevRatio := strings.TrimSpace(b.VisualConfig.Ratio)
	prevResolution := strings.TrimSpace(b.VisualConfig.Resolution)
	prevRefsSig := batchRefsSignature(b)
	prevIPMode := NormalizeIPRefMode(firstStr(b.VisualConfig.IPRefMode, b.Persona.IPRefMode))
	prevIPSpecs, _ := splitBatchRefs(b)
	prevHasIPRefs := len(prevIPSpecs) > 0

	if req.Persona != nil {
		b.Persona = *req.Persona
	}
	if req.WorkflowKind != nil {
		b.WorkflowKind = NormalizeWorkflowKind(*req.WorkflowKind)
	}
	if req.FormatStrategy != nil {
		b.FormatStrategy = NormalizeFormatStrategy(*req.FormatStrategy)
	}
	if req.CustomLayoutStrategy != nil {
		b.CustomLayoutStrategy = NormalizeCustomLayoutStrategy(req.CustomLayoutStrategy)
	}
	if req.StoryboardStrategy != nil {
		b.StoryboardStrategy = NormalizeStoryboardStrategy(req.StoryboardStrategy)
	}
	if req.NovelBible != nil {
		b.NovelBible = NormalizeNovelBible(req.NovelBible)
	}
	if req.GateMode != nil {
		prevGate := b.GateMode
		b.GateMode = NormalizeGateMode(*req.GateMode)
		if prevGate != b.GateMode {
			if b.GateMode == GatePlanFirst {
				b.RunQuotaRemaining = 0
				for i := range b.Items {
					if b.Items[i].Enabled && b.Items[i].Status == "pending" {
						b.PlanApproved = false
						break
					}
				}
			} else if b.GateMode == GatePlanEach {
				b.RunQuotaRemaining = 0
				for i := range b.Items {
					if b.Items[i].Enabled && b.Items[i].Status == "pending" {
						b.Items[i].PlanApproved = false
					}
				}
			}
		}
	}
	if req.StyleStrategy != nil {
		b.StyleStrategy = NormalizeStyleStrategy(*req.StyleStrategy)
	}
	if req.StylePool != nil {
		b.StylePool = cleanStylePool(*req.StylePool)
	}
	if req.OnError != nil {
		b.OnError = NormalizeOnError(*req.OnError)
	}
	if req.VisualConfig != nil {
		b.VisualConfig = *req.VisualConfig
	}
	if req.CopyConfig != nil {
		b.CopyConfig = *req.CopyConfig
	}
	if req.PlanSkillIDs != nil {
		cleaned := make([]string, 0, len(*req.PlanSkillIDs))
		for _, id := range *req.PlanSkillIDs {
			if id = strings.TrimSpace(id); id != "" {
				cleaned = append(cleaned, id)
			}
		}
		b.PlanSkillIDs = cleaned
	}
	if req.NovelAutopilot != nil {
		b.NovelAutopilot = req.NovelAutopilot
	}
	if req.TopicFilePath != nil {
		b.TopicFilePath = strings.TrimSpace(*req.TopicFilePath)
	}
	hasExplicitSlidePatch := false
	if req.Items != nil {
		for _, inc := range req.Items {
			if len(inc.PlanSlides) > 0 {
				hasExplicitSlidePatch = true
				break
			}
		}
		defCount := clampBatchImageCount(b.Persona.DefaultImageCount, 6)
		b.Items = MergeBatchTopicItems(b.Items, req.Items, defCount)
	}
	normalizeBatchDoc(b)

	nextRefsSig := batchRefsSignature(b)
	nextIPMode := NormalizeIPRefMode(firstStr(b.VisualConfig.IPRefMode, b.Persona.IPRefMode))
	nextIPSpecs, _ := splitBatchRefs(b)
	nextHasIPRefs := len(nextIPSpecs) > 0
	refsChanged := prevRefsSig != nextRefsSig
	ipModeOrPresenceChanged := prevIPMode != nextIPMode || prevHasIPRefs != nextHasIPRefs

	styleChanged := prevStrategy != b.StyleStrategy ||
		prevPool != strings.Join(cleanStylePool(b.StylePool), ",") ||
		!strings.EqualFold(prevStyle1, strings.TrimSpace(b.VisualConfig.Style1)) ||
		!strings.EqualFold(prevStyle2, strings.TrimSpace(b.VisualConfig.Style2)) ||
		prevModelRef != strings.TrimSpace(b.VisualConfig.ModelRef)
	visualChanged := styleChanged ||
		refsChanged ||
		!strings.EqualFold(prevLayout, strings.TrimSpace(b.VisualConfig.Layout)) ||
		prevRatio != strings.TrimSpace(b.VisualConfig.Ratio) ||
		prevResolution != strings.TrimSpace(b.VisualConfig.Resolution)

	if req.ApplyToFailed || styleChanged || visualChanged {
		for i := range b.Items {
			st := b.Items[i].Status
			if st == "failed" || st == "partial" || st == "pending" || st == "plan_ready" {
				if (req.ApplyToFailed || styleChanged) && st != "partial" {
					b.Items[i].ResolvedStyle = ""
					b.Items[i].StyleReason = ""
				} else if styleChanged {
					b.Items[i].ResolvedStyle = ""
					b.Items[i].StyleReason = ""
				}
				if ipModeOrPresenceChanged && !hasExplicitSlidePatch && len(b.Items[i].PlanSlides) > 0 {
					for sIdx := range b.Items[i].PlanSlides {
						b.Items[i].PlanSlides[sIdx].UseRef = nil
						b.Items[i].PlanSlides[sIdx].RefReason = ""
					}
					b.Items[i].PlanSlides = applyIPRefModeToSlides(b.Items[i].PlanSlides, nextIPMode, nextHasIPRefs)
				}
				if st == "failed" {
					b.Items[i].RunID = ""
					b.Items[i].Error = ""
					if len(b.Items[i].PlanSlides) > 0 {
						b.Items[i].Status = "plan_ready"
					} else {
						b.Items[i].Status = "pending"
					}
				} else if st == "partial" && (req.ApplyToFailed || visualChanged) {
					b.Items[i].Error = ""
				}
			}
		}
	}
	if err := runner.saveDocLocked(b); err != nil {
		runner.mu.Unlock()
		return nil, err
	}
	copyDoc := *b
	runner.mu.Unlock()
	runner.emitBatch(&copyDoc)
	return runner.summaryView(&copyDoc), nil
}

func (s *Server) canvasBatchRetryTopic(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Stage string `json:"stage"` // all | images | redraw | copy
	}
	_ = decode(r, &body)
	runner := s.xhsBatch()
	b, err := runner.RetryTopic(r.PathValue("id"), r.PathValue("topicId"), body.Stage)
	if err != nil {
		return nil, err
	}
	return runner.summaryView(b), nil
}

func (s *Server) canvasBatchPlanTopic(w http.ResponseWriter, r *http.Request) (any, error) {
	runner := s.xhsBatch()
	b, err := runner.PlanSingleTopic(r.Context(), r.PathValue("id"), r.PathValue("topicId"))
	if err != nil {
		return nil, err
	}
	return runner.summaryView(b), nil
}

func (s *Server) canvasBatchRunTopic(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Redraw bool `json:"redraw"`
	}
	_ = decode(r, &body)
	runner := s.xhsBatch()
	b, err := runner.RunSingleTopic(r.PathValue("id"), r.PathValue("topicId"), body.Redraw)
	if err != nil {
		return nil, err
	}
	return runner.summaryView(b), nil
}

func (s *Server) canvasBatchPlanSlide(w http.ResponseWriter, r *http.Request) (any, error) {
	slideIdx, err := strconv.Atoi(strings.TrimSpace(r.PathValue("slideIndex")))
	if err != nil || slideIdx < 0 {
		return nil, bad("无效的分镜页码")
	}
	var opts PlanSingleSlideOptions
	_ = decode(r, &opts)
	runner := s.xhsBatch()
	return runner.PlanSingleSlide(r.Context(), r.PathValue("id"), r.PathValue("topicId"), slideIdx, opts)
}

func (s *Server) canvasBatchGenerateSlide(w http.ResponseWriter, r *http.Request) (any, error) {
	slideIdx, err := strconv.Atoi(strings.TrimSpace(r.PathValue("slideIndex")))
	if err != nil || slideIdx < 0 {
		return nil, bad("无效的分镜页码")
	}
	runner := s.xhsBatch()
	return runner.GenerateSingleSlide(r.Context(), r.PathValue("id"), r.PathValue("topicId"), slideIdx)
}

// canvasBatchExportAll writes every completed note in the batch to a clean
// directory tree: <dest>/<batchName>_<id>/01_<topic>/01.jpg.. + 笔记文案.txt.
func (s *Server) canvasBatchExportAll(w http.ResponseWriter, r *http.Request) (any, error) {
	runner := s.xhsBatch()
	b, err := runner.loadDoc(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		Dest   string `json:"dest"`
		Reveal bool   `json:"reveal"`
	}
	_ = decode(r, &body)

	base := strings.TrimSpace(body.Dest)
	if base == "" {
		base = filepath.Join(settings.Get().WorksDir, "exports")
	}
	batchFolder := sanitizeName(firstNRunes(firstStr(b.Title, b.Persona.Name, "小红书批量笔记"), 24))
	if batchFolder == "" {
		batchFolder = "小红书批量笔记"
	}
	rootDir := filepath.Join(base, batchFolder+"_"+strings.TrimPrefix(b.ID, "xhsb_"))
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		return nil, err
	}

	exportedCount := 0
	var exportedDirs []string
	for idx, it := range b.Items {
		if it.PostID == "" {
			continue
		}
		doc, p, err := s.loadPost(it.PostID)
		if err != nil {
			continue
		}
		imgs := s.resolvePostImages(p)
		if len(imgs) == 0 {
			continue
		}
		cover := 0
		if p.CoverIndex < len(p.Images) {
			for j, im := range imgs {
				if im.ImageID == p.Images[p.CoverIndex].ImageID {
					cover = j
				}
			}
		}
		ordered := append([]postImageView{imgs[cover]}, append(append([]postImageView{}, imgs[:cover]...), imgs[cover+1:]...)...)

		subName := sanitizeName(firstNRunes(firstStr(p.Title, it.Topic, fmt.Sprintf("笔记%02d", idx+1)), 22))
		if subName == "" {
			subName = fmt.Sprintf("笔记%02d", idx+1)
		}
		subDir := filepath.Join(rootDir, fmt.Sprintf("%02d_%s", idx+1, subName))
		_ = os.RemoveAll(subDir)
		if err := os.MkdirAll(subDir, 0o755); err != nil {
			return nil, err
		}
		written := 0
		for _, im := range ordered {
			raw, rErr := os.ReadFile(im.Path)
			if rErr != nil {
				continue
			}
			written++
			if p.Platform == "xiaohongshu" {
				if out, cErr := fitRatio34JPEG(raw); cErr == nil {
					_ = os.WriteFile(filepath.Join(subDir, fmt.Sprintf("%02d.jpg", written)), out, 0o644)
					continue
				}
			}
			ext := strings.ToLower(filepath.Ext(im.Path))
			if ext == "" {
				ext = ".png"
			}
			_ = os.WriteFile(filepath.Join(subDir, fmt.Sprintf("%02d%s", written, ext)), raw, 0o644)
		}
		if written == 0 {
			continue
		}
		_ = os.WriteFile(filepath.Join(subDir, "笔记文案.txt"), []byte(postText(p)), 0o644)
		p.Status = "exported"
		p.ExportedAt = store.Now()
		_ = s.savePost(&doc, p)
		exportedCount++
		exportedDirs = append(exportedDirs, subDir)
	}
	if exportedCount == 0 {
		return nil, bad("该批次尚无已完成的笔记可供导出")
	}
	if NormalizeWorkflowKind(b.WorkflowKind) == WorkflowKindNovelPromo && b.NovelBible != nil {
		if nbBytes, mErr := json.MarshalIndent(b.NovelBible, "", "  "); mErr == nil {
			_ = os.WriteFile(filepath.Join(rootDir, "设定圣经.json"), nbBytes, 0o644)
		}
	}
	if body.Reveal && s.Host != nil {
		_ = s.Host.OpenPath(rootDir)
	}
	return map[string]any{
		"ok":    true,
		"dir":   rootDir,
		"count": exportedCount,
		"dirs":  exportedDirs,
	}, nil
}
