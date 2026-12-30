package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

// Works organization REST handlers (#862): virtual collections, multi-tags,
// batch star, batch ZIP export, and AI smart auto-organize (plan + apply).

var orgPaletteColors = []string{
	"#B74227", "#2E6F4E", "#3B5B8A", "#B07D2B", "#7C4A7A", "#5C6670",
}

func (s *Server) worksOrg(w http.ResponseWriter, r *http.Request) (any, error) {
	facets, err := s.DB.GetWorksFacets()
	if err != nil {
		return nil, err
	}
	snap := s.getWorksFileHealthSmart()
	facets.Smart.Missing = len(snap.MissingItems)
	if len(snap.MissingItems) > 0 {
		sevenDaysAgo := time.Now().AddDate(0, 0, -7).UTC().Format(time.RFC3339)
		missUnorg := 0
		missStar := 0
		missHot := 0
		missRecent := 0
		colMiss := map[string]int{}
		for _, it := range snap.MissingItems {
			run := it.Run
			if len(run.CollectionIDs) == 0 {
				missUnorg++
			}
			for _, cid := range run.CollectionIDs {
				colMiss[cid]++
			}
			if run.Starred {
				missStar++
			}
			if run.CreatedAt >= sevenDaysAgo {
				missRecent++
			}
			if len(run.Meta) > 0 && strings.Contains(string(run.Meta), `"rating":"hot"`) {
				missHot++
			}
		}
		if facets.Smart.All >= len(snap.MissingItems) {
			facets.Smart.All -= len(snap.MissingItems)
		}
		if facets.Smart.Unorganized >= missUnorg {
			facets.Smart.Unorganized -= missUnorg
		}
		if facets.Smart.Starred >= missStar {
			facets.Smart.Starred -= missStar
		}
		if facets.Smart.Hot >= missHot {
			facets.Smart.Hot -= missHot
		}
		if facets.Smart.Recent7d >= missRecent {
			facets.Smart.Recent7d -= missRecent
		}
		for i := range facets.Collections {
			if m := colMiss[facets.Collections[i].ID]; m > 0 && facets.Collections[i].RunCount >= m {
				facets.Collections[i].RunCount -= m
			}
		}
	}
	return map[string]any{
		"facets":      facets,
		"collections": facets.Collections,
		"tags":        facets.Tags,
	}, nil
}

func (s *Server) workCollectionCreate(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Name  string `json:"name"`
		Color string `json:"color"`
		Icon  string `json:"icon"`
	}
	if err := decode(r, &body); err != nil {
		return nil, bad(err.Error())
	}
	col, err := s.DB.CreateWorkCollection(body.Name, body.Color, body.Icon)
	if err != nil {
		return nil, bad(err.Error())
	}
	s.Emit("work_updated", map[string]any{"collectionId": col.ID})
	return map[string]any{"collection": col}, nil
}

func (s *Server) workCollectionUpdate(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	var body struct {
		Name  string `json:"name"`
		Color string `json:"color"`
		Icon  string `json:"icon"`
	}
	if err := decode(r, &body); err != nil {
		return nil, bad(err.Error())
	}
	col, err := s.DB.UpdateWorkCollection(id, body.Name, body.Color, body.Icon)
	if errors.Is(err, store.ErrNotFound) {
		return nil, notFound("作品集不存在")
	}
	if err != nil {
		return nil, bad(err.Error())
	}
	s.Emit("work_updated", map[string]any{"collectionId": col.ID})
	return map[string]any{"collection": col}, nil
}

func (s *Server) workCollectionDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	if err := s.DB.DeleteWorkCollection(id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, notFound("作品集不存在")
		}
		return nil, err
	}
	s.Emit("work_updated", map[string]any{"deletedCollectionId": id})
	return okv, nil
}

func (s *Server) workCollectionItems(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	var body struct {
		RunIDs []string `json:"runIds"`
		Action string   `json:"action"` // add (default) | remove
	}
	if err := decode(r, &body); err != nil {
		return nil, bad(err.Error())
	}
	if len(body.RunIDs) == 0 {
		return nil, bad("请先选择要操作的作品")
	}
	var changed int
	var err error
	if strings.EqualFold(strings.TrimSpace(body.Action), "remove") {
		changed, err = s.DB.RemoveRunsFromCollection(id, body.RunIDs)
	} else {
		changed, err = s.DB.AddRunsToCollection(id, body.RunIDs)
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, notFound("作品集不存在")
	}
	if err != nil {
		return nil, err
	}
	s.Emit("work_updated", map[string]any{"collectionId": id})
	return map[string]any{"ok": true, "changed": changed}, nil
}

func (s *Server) worksBatchTags(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		RunIDs []string `json:"runIds"`
		Add    []string `json:"add"`
		Remove []string `json:"remove"`
	}
	if err := decode(r, &body); err != nil {
		return nil, bad(err.Error())
	}
	if len(body.RunIDs) == 0 {
		return nil, bad("请先选择要打标的作品")
	}
	if err := s.DB.BatchUpdateRunTags(body.RunIDs, body.Add, body.Remove); err != nil {
		return nil, err
	}
	s.Emit("work_updated", map[string]any{"tagsUpdated": len(body.RunIDs)})
	return okv, nil
}

func (s *Server) worksBatchStar(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		RunIDs  []string `json:"runIds"`
		Starred bool     `json:"starred"`
	}
	if err := decode(r, &body); err != nil {
		return nil, bad(err.Error())
	}
	if len(body.RunIDs) == 0 {
		return nil, bad("请先选择要操作的作品")
	}
	updated, err := s.DB.BatchSetStarred(body.RunIDs, body.Starred)
	if err != nil {
		return nil, err
	}
	s.Emit("work_updated", map[string]any{"starred": body.Starred, "updated": updated})
	return map[string]any{"ok": true, "updated": updated}, nil
}

func sanitizeZipTitle(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "未命名"
	}
	repl := strings.NewReplacer(
		"\\", "_", "/", "_", ":", "_", "*", "_", "?", "_",
		`"`, "_", "<", "_", ">", "_", "|", "_", "\r", "", "\n", "", "\t", " ",
	)
	s = strings.TrimSpace(repl.Replace(s))
	if len([]rune(s)) > 24 {
		s = string([]rune(s)[:24])
	}
	if s == "" {
		return "未命名"
	}
	return s
}

func (s *Server) worksBatchExport(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		RunIDs []string `json:"runIds"`
		Reveal bool     `json:"reveal"`
	}
	if err := decode(r, &body); err != nil {
		return nil, bad(err.Error())
	}
	if len(body.RunIDs) == 0 {
		return nil, bad("请先选择要导出的作品")
	}
	exportDir := filepath.Join(settings.Get().WorksDir, "exports")
	_ = os.MkdirAll(exportDir, 0o755)
	outName := fmt.Sprintf("作品批量导出_%s.zip", s.exportNow().Format("20060102_150405"))
	outPath := uniqueDestPath(exportDir, outName)
	outName = filepath.Base(outPath)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	usedNames := map[string]bool{}
	written := 0

	for _, rid := range body.RunIDs {
		run, err := s.DB.GetRun(strings.TrimSpace(rid))
		if err != nil {
			continue
		}
		normalizeRunDisplayTitle(&run)
		safeTitle := sanitizeZipTitle(run.Title)
		for _, im := range run.Images {
			if im.Status != "done" || strings.TrimSpace(im.Path) == "" {
				continue
			}
			raw, err := os.ReadFile(im.Path)
			if err != nil {
				continue
			}
			written++
			base := filepath.Base(im.Path)
			entry := fmt.Sprintf("%03d_%s_%s", written, safeTitle, base)
			if usedNames[strings.ToLower(entry)] {
				ext := filepath.Ext(entry)
				stem := strings.TrimSuffix(entry, ext)
				entry = fmt.Sprintf("%s_%d%s", stem, written, ext)
			}
			usedNames[strings.ToLower(entry)] = true
			fw, err := zw.Create(entry)
			if err != nil {
				continue
			}
			_, _ = fw.Write(raw)
		}
	}
	_ = zw.Close()
	if written == 0 {
		return nil, bad("所选作品中没有可导出的本地已完成图片")
	}
	if err := os.WriteFile(outPath, buf.Bytes(), 0o644); err != nil {
		return nil, err
	}
	tok := s.registerExportDownload(outPath, outName)
	revealed := false
	if body.Reveal && s.Host != nil {
		revealed = s.Host.OpenPath(outPath) == nil
	}
	return map[string]any{
		"ok":          true,
		"path":        outPath,
		"dir":         exportDir,
		"fileName":    outName,
		"downloadUrl": "/api/images/export-download?token=" + tok,
		"count":       written,
		"revealed":    revealed,
	}, nil
}

// ---------- AI Smart Auto-Organize ----------

type workOrganizeProposal struct {
	Name         string   `json:"name"`
	Color        string   `json:"color"`
	Icon         string   `json:"icon"`
	Reason       string   `json:"reason,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	RunIDs       []string `json:"runIds"`
	SampleThumbs []string `json:"sampleThumbs,omitempty"`
}

func firstDoneThumb(run store.Run) string {
	for _, im := range run.Images {
		if im.Status == "done" && strings.TrimSpace(im.Path) != "" {
			if strings.TrimSpace(im.Thumb) != "" {
				return im.Thumb
			}
			return im.Path
		}
	}
	return ""
}

func primaryRecipeStyle(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, k := range []string{"style", "style1"} {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	if arr, ok := m["styleIds"].([]any); ok && len(arr) > 0 {
		if s, ok := arr[0].(string); ok {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func parseWorkOrganizePlanJSON(raw string, validIDs map[string]bool) (string, []workOrganizeProposal, error) {
	cand := strings.TrimSpace(extractJSON(raw))
	if cand == "" {
		cand = strings.TrimSpace(stripJSONCandidate(raw))
	}
	if cand == "" {
		return "", nil, fmt.Errorf("未检测到 JSON")
	}
	var parsed struct {
		Summary     string                 `json:"summary"`
		Collections []workOrganizeProposal `json:"collections"`
	}
	if err := json.Unmarshal([]byte(cand), &parsed); err != nil {
		return "", nil, fmt.Errorf("AI 返回的整理方案 JSON 不完整，请重试")
	}
	var clean []workOrganizeProposal
	for i, c := range parsed.Collections {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		seen := map[string]bool{}
		var rids []string
		for _, rid := range c.RunIDs {
			rid = strings.TrimSpace(rid)
			if rid != "" && validIDs[rid] && !seen[rid] {
				seen[rid] = true
				rids = append(rids, rid)
			}
		}
		if len(rids) == 0 {
			continue
		}
		color := strings.TrimSpace(c.Color)
		if len(color) != 7 || !strings.HasPrefix(color, "#") {
			color = orgPaletteColors[i%len(orgPaletteColors)]
		}
		icon := strings.TrimSpace(c.Icon)
		if icon == "" {
			icon = "📁"
		}
		var tags []string
		for _, t := range c.Tags {
			tt := strings.TrimLeft(strings.TrimSpace(t), "#＃")
			if tt != "" && len(tags) < 4 {
				tags = append(tags, tt)
			}
		}
		clean = append(clean, workOrganizeProposal{
			Name:   name,
			Color:  color,
			Icon:   icon,
			Reason: strings.TrimSpace(c.Reason),
			Tags:   tags,
			RunIDs: rids,
		})
	}
	if len(clean) == 0 {
		return "", nil, fmt.Errorf("未生成有效作品集分组")
	}
	return strings.TrimSpace(parsed.Summary), clean, nil
}

func buildHeuristicWorkOrganizePlan(runs []store.Run, instruction string) (string, []workOrganizeProposal) {
	type bucket struct {
		name   string
		color  string
		icon   string
		reason string
		tags   []string
		runIDs []string
	}
	buckets := map[string]*bucket{}
	add := func(key, name, color, icon, reason string, tags []string, rid string) {
		b, ok := buckets[key]
		if !ok {
			b = &bucket{name: name, color: color, icon: icon, reason: reason, tags: tags}
			buckets[key] = b
		}
		b.runIDs = append(b.runIDs, rid)
	}

	inst := strings.TrimSpace(instruction)
	instMode := ""
	switch {
	case inst != "" && (strings.Contains(inst, "月") || strings.Contains(inst, "时间") || strings.Contains(inst, "日期")):
		instMode = "month"
		for _, r := range runs {
			ym := "未知时间"
			label := "未知时间"
			if len(r.CreatedAt) >= 7 {
				ym = r.CreatedAt[:7]
				label = fmt.Sprintf("%s年%s月", ym[:4], ym[5:7])
			}
			add("m_"+ym, label, "#3B5B8A", "📅", "按创作月份自动归档", []string{label}, r.ID)
		}
	case inst != "" && (strings.Contains(inst, "画风") || strings.Contains(inst, "风格")):
		instMode = "style"
		for _, r := range runs {
			st := primaryRecipeStyle(r.Recipe)
			if st == "" {
				st = "未标画风"
			}
			colorIdx := len(st) % len(orgPaletteColors)
			tags := []string{"画风分组"}
			if st != "未标画风" {
				tags = []string{st}
			}
			add("st_"+st, st, orgPaletteColors[colorIdx], "🎨", "按作品配方中的主画风归类", tags, r.ID)
		}
	case inst != "" && strings.Contains(inst, "模型"):
		instMode = "model"
		for _, r := range runs {
			ml := strings.TrimSpace(r.ModelLabel)
			if ml == "" {
				ml = strings.TrimSpace(r.Model)
			}
			if ml == "" {
				ml = "其他模型"
			}
			colorIdx := len(ml) % len(orgPaletteColors)
			add("md_"+ml, ml, orgPaletteColors[colorIdx], "🤖", "按生图模型归类", []string{ml}, r.ID)
		}
	default:
		for _, r := range runs {
			title := strings.TrimSpace(r.Title)
			switch {
			case strings.Contains(title, "角色定妆") || strings.Contains(title, "素模") || strings.Contains(title, "三视图") || strings.Contains(title, "设定圣经"):
				add("char_design", "角色定妆与设定", "#7C4A7A", "👤", "角色三视图、素模基准与设定圣经相关作品", []string{"角色定妆", "设定"}, r.ID)
			case strings.Contains(title, "场景空镜") || strings.Contains(title, "道具"):
				add("scene_prop", "场景与道具资产", "#2E6F4E", "🏞️", "场景空镜与关键道具设定图", []string{"场景", "道具"}, r.ID)
			case r.Mode == "article":
				add("article_img", "文章专栏配图", "#3B5B8A", "📖", "由文章创作栏目生成的封面与正文插图", []string{"文章配图"}, r.ID)
			case strings.Contains(title, "单词") || strings.Contains(title, "词根") || strings.Contains(title, "词卡") || strings.Contains(title, "pre+") || strings.Contains(title, "流程"):
				add("edu_card", "知识图解与词卡", "#B07D2B", "✨", "词根图解、流程框架与知识卡片", []string{"知识图解"}, r.ID)
			case r.Mode == "canvas":
				add("canvas_wf", "画布工作流批量图", "#B74227", "🎨", "由画布工作流批量生成的套图与海报", []string{"画布出图"}, r.ID)
			case r.Mode == "series":
				add("series_set", "系列套图合集", "#3B5B8A", "🖼️", "多页系列图文作品", []string{"系列套图"}, r.ID)
			default:
				add("daily_single", "灵感单图", "#5C6670", "📁", "生图工作台单图与快速实验作品", []string{"日常灵感"}, r.ID)
			}
		}
	}

	keys := make([]string, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	if instMode == "month" {
		sort.Slice(keys, func(i, j int) bool {
			return keys[i] > keys[j]
		})
	} else {
		sort.Slice(keys, func(i, j int) bool {
			return len(buckets[keys[i]].runIDs) > len(buckets[keys[j]].runIDs)
		})
	}
	out := make([]workOrganizeProposal, 0, len(keys))
	for _, k := range keys {
		b := buckets[k]
		out = append(out, workOrganizeProposal{
			Name:   b.name,
			Color:  b.color,
			Icon:   b.icon,
			Reason: b.reason,
			Tags:   b.tags,
			RunIDs: b.runIDs,
		})
	}
	summary := fmt.Sprintf("已按主题与创作来源自动拟定 %d 个作品集（本地智能规则归类），请预览勾选后应用。", len(out))
	switch instMode {
	case "month":
		summary = fmt.Sprintf("已按需求「%s」按创作月份拟定 %d 个作品集（本地智能规则），请预览勾选后应用。", inst, len(out))
	case "style":
		summary = fmt.Sprintf("已按需求「%s」按主画风拟定 %d 个作品集（本地智能规则），请预览勾选后应用。", inst, len(out))
	case "model":
		summary = fmt.Sprintf("已按需求「%s」按生图模型拟定 %d 个作品集（本地智能规则），请预览勾选后应用。", inst, len(out))
	}
	return summary, out
}

func (s *Server) worksAIOrganizePlan(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Scope       string `json:"scope"` // unorganized (default) | all
		Limit       int    `json:"limit"`
		ModelRef    string `json:"modelRef"`
		Instruction string `json:"instruction"`
	}
	_ = decode(r, &body)
	instruction := strings.TrimSpace(body.Instruction)
	if body.Limit <= 0 || body.Limit > 160 {
		body.Limit = 120
	}
	q := store.RunQuery{
		HasImages: true,
		Limit:     body.Limit,
	}
	if strings.TrimSpace(body.Scope) != "all" {
		q.CollectionID = "__unorganized__"
	}
	runs, _, err := s.DB.ListRuns(q)
	if err != nil {
		return nil, err
	}
	if len(runs) == 0 {
		return map[string]any{
			"ok":          true,
			"totalRuns":   0,
			"summary":     "当前没有需要整理的未归类作品，所有作品都已整整齐齐啦。",
			"collections": []workOrganizeProposal{},
			"degraded":    false,
		}, nil
	}

	validIDs := make(map[string]bool, len(runs))
	byID := make(map[string]store.Run, len(runs))
	var lines []string
	for i := range runs {
		normalizeRunDisplayTitle(&runs[i])
		run := runs[i]
		validIDs[run.ID] = true
		byID[run.ID] = run
		day := ""
		if len(run.CreatedAt) >= 10 {
			day = run.CreatedAt[:10]
		}
		style := primaryRecipeStyle(run.Recipe)
		prompt := strings.ReplaceAll(strings.TrimSpace(run.OriginalRequest), "\n", " ")
		if len([]rune(prompt)) > 40 {
			prompt = string([]rune(prompt)[:40])
		}
		lines = append(lines, fmt.Sprintf("- id=%s | mode=%s | date=%s | style=%s | title=%s | req=%s",
			run.ID, run.Mode, day, style, run.Title, prompt))
	}

	existingCols, _ := s.DB.ListWorkCollections()
	var existingNames []string
	for _, c := range existingCols {
		existingNames = append(existingNames, c.Name)
	}

	sysPrompt := `你是专业的数字资产与 AI 作品库整理顾问。请根据给定作品清单（id / mode / date / style / title / req），把它们归类到清晰、实用、符合创作者直觉的「虚拟作品集」，并为每个作品集推荐 1~3 个简短标签（2~6字）。

重要规则：如果用户提供了「用户归类需求」，必须严格优先遵循用户的分组维度、命名风格、标签偏好与筛选要求；未指定时再默认按题材与用途归为 3~6 个作品集。

输出要求：只返回严格合法的 JSON 对象（不要 Markdown 代码块）：
{
  "summary": "一句简洁总结（如：已按题材与用途将 42 组作品整理为 5 个作品集）",
  "collections": [
    {
      "name": "作品集名称（4~12字）",
      "color": "#B74227",
      "icon": "📁",
      "reason": "简短归类依据（10~24字）",
      "tags": ["标签1", "标签2"],
      "runIds": ["必须原样复制清单中的 id"]
    }
  ]
}
颜色可选：#B74227, #2E6F4E, #3B5B8A, #B07D2B, #7C4A7A, #5C6670。尽量把每个作品只放进最合适的 1 个作品集，优先复用已有的同名作品集。`

	reqHeader := ""
	if instruction != "" {
		reqHeader = fmt.Sprintf("用户归类需求：%s\n\n", instruction)
	}
	userPrompt := fmt.Sprintf("%s已有作品集：%s\n\n待整理作品（共 %d 组）：\n%s",
		reqHeader,
		strings.Join(existingNames, "、"),
		len(runs),
		strings.Join(lines, "\n"),
	)

	var summary string
	var proposals []workOrganizeProposal
	degraded := false

	chatRes, llmErr := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sysPrompt,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userPrompt}},
		JSONMode:   true,
		MaxTokens:  3200,
	})
	if llmErr == nil {
		if sm, cols, pErr := parseWorkOrganizePlanJSON(asString(chatRes["text"]), validIDs); pErr == nil {
			summary = sm
			proposals = cols
		}
	}
	if len(proposals) == 0 {
		degraded = true
		summary, proposals = buildHeuristicWorkOrganizePlan(runs, instruction)
	}

	// Attach up to 3 preview thumbnails per proposed collection
	for i := range proposals {
		for _, rid := range proposals[i].RunIDs {
			if len(proposals[i].SampleThumbs) >= 3 {
				break
			}
			if run, ok := byID[rid]; ok {
				if th := firstDoneThumb(run); th != "" {
					proposals[i].SampleThumbs = append(proposals[i].SampleThumbs, th)
				}
			}
		}
	}

	return map[string]any{
		"ok":          true,
		"totalRuns":   len(runs),
		"summary":     summary,
		"collections": proposals,
		"degraded":    degraded,
	}, nil
}

func (s *Server) worksAIOrganizeApply(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Collections []workOrganizeProposal `json:"collections"`
	}
	if err := decode(r, &body); err != nil {
		return nil, bad(err.Error())
	}
	if len(body.Collections) == 0 {
		return nil, bad("没有可应用的归类分组")
	}

	createdCount := 0
	assignedCount := 0
	taggedCount := 0
	for _, prop := range body.Collections {
		name := strings.TrimSpace(prop.Name)
		if name == "" || len(prop.RunIDs) == 0 {
			continue
		}
		col, found, err := s.DB.FindWorkCollectionByName(name)
		if err != nil {
			return nil, err
		}
		if !found {
			col, err = s.DB.CreateWorkCollection(name, prop.Color, prop.Icon)
			if err != nil {
				return nil, err
			}
			createdCount++
		}
		added, err := s.DB.AddRunsToCollection(col.ID, prop.RunIDs)
		if err != nil {
			return nil, err
		}
		assignedCount += added
		if len(prop.Tags) > 0 {
			if err := s.DB.BatchUpdateRunTags(prop.RunIDs, prop.Tags, nil); err != nil {
				return nil, err
			}
			taggedCount += len(prop.RunIDs)
		}
	}
	s.Emit("work_updated", map[string]any{"aiOrganized": true})
	return map[string]any{
		"ok":                 true,
		"collectionsCreated": createdCount,
		"assignedRuns":       assignedCount,
		"taggedRuns":         taggedCount,
	}, nil
}

// autoAssignUpstreamCollection best-effort files canvas/article runs into a
// matching virtual collection named after their non-placeholder project title.
func (s *Server) autoAssignUpstreamCollection(mode, groupTitle, title, runID string) {
	if s.DB == nil || strings.TrimSpace(runID) == "" {
		return
	}
	m := strings.ToLower(strings.TrimSpace(mode))
	if m != "canvas" && m != "article" {
		return
	}
	colName := strings.TrimSpace(groupTitle)
	if colName == "" && m == "article" {
		colName = strings.TrimSpace(title)
	}
	// Strip common suffix added to inline ref portrait runs.
	colName = strings.TrimSpace(strings.TrimSuffix(colName, "· 角色定妆图"))
	if colName == "" {
		return
	}
	switch colName {
	case "画布工作流", "未命名画布", "新建画布", "文章配图", "未命名文章", "手绘风创作", "直出创作", "AI 策划草稿":
		return
	}
	if len([]rune(colName)) > 40 {
		colName = string([]rune(colName)[:40])
	}
	color := "#B74227"
	icon := "🧩"
	if m == "article" {
		color = "#3B5B8A"
		icon = "📖"
	}
	col, found, err := s.DB.FindWorkCollectionByName(colName)
	if err != nil {
		return
	}
	if !found {
		col, err = s.DB.CreateWorkCollection(colName, color, icon)
		if err != nil {
			return
		}
	}
	_, _ = s.DB.AddRunsToCollection(col.ID, []string{runID})
}
