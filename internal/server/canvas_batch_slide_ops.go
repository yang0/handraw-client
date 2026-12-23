package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/yang0/handraw-client/internal/providers"
)

// Director-grade Review Studio slide editing APIs (#835):
// - POST /api/canvas/batch/{id}/items/{topicId}/slides/insert
// - POST /api/canvas/batch/{id}/items/{topicId}/slides/{slideIndex}/split
// - POST /api/canvas/batch/{id}/items/{topicId}/slides/batch-patch

func (s *Server) canvasBatchInsertSlide(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	topicID := r.PathValue("topicId")
	var req struct {
		AfterIndex  int    `json:"afterIndex"`  // -1 = insert at beginning; 0..len-1 = insert after that index
		Mode        string `json:"mode"`        // blank | ai
		Instruction string `json:"instruction"` // optional director prompt for AI bridge slide
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.xhsBatch().InsertSlide(r.Context(), id, topicID, req.AfterIndex, req.Mode, req.Instruction)
}

func (s *Server) canvasBatchSplitSlide(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	topicID := r.PathValue("topicId")
	slideIdx, err := strconv.Atoi(strings.TrimSpace(r.PathValue("slideIndex")))
	if err != nil || slideIdx < 0 {
		return nil, bad("无效的分镜页码")
	}
	var req struct {
		Instruction string `json:"instruction"`
	}
	_ = decode(r, &req)
	return s.xhsBatch().SplitSlide(r.Context(), id, topicID, slideIdx, req.Instruction)
}

func (s *Server) canvasBatchPatchSlidePrompts(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	topicID := r.PathValue("topicId")
	var req struct {
		SlideIndices []int  `json:"slideIndices"`
		Instruction  string `json:"instruction"`
		Target       string `json:"target"` // auto | theme | prompt
		SkipLocked   *bool  `json:"skipLocked"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	skipLocked := true
	if req.SkipLocked != nil {
		skipLocked = *req.SkipLocked
	}
	return s.xhsBatch().BatchPatchSlidePrompts(r.Context(), id, topicID, req.SlideIndices, req.Instruction, req.Target, skipLocked)
}

func cloneSlideAssetsFromNeighbor(neighbor *BatchSlidePlan) BatchSlidePlan {
	if neighbor == nil {
		return BatchSlidePlan{Role: "body", VisualKind: "comic_panel"}
	}
	looks := cloneStringMap(neighbor.CharacterLooks)
	return BatchSlidePlan{
		Role:           "body",
		VisualKind:     firstStr(neighbor.VisualKind, "comic_panel"),
		Layout:         neighbor.Layout,
		CharacterIDs:   append([]string(nil), neighbor.CharacterIDs...),
		CharacterLooks: looks,
		PropIDs:        append([]string(nil), neighbor.PropIDs...),
		SceneID:        neighbor.SceneID,
		SceneVariantID: neighbor.SceneVariantID,
		ComicNarration: neighbor.ComicNarration,
		ComicBubble:    neighbor.ComicBubble,
		UseRef:         neighbor.UseRef,
	}
}

func (r *XHSBatchRunner) InsertSlide(ctx context.Context, batchID, topicID string, afterIndex int, mode, instruction string) (map[string]any, error) {
	r.mu.Lock()
	if _, running := r.active[batchID]; running {
		r.mu.Unlock()
		return nil, bad("请先暂停当前批跑任务，再插入分镜")
	}
	b, err := r.loadDoc(batchID)
	if err != nil {
		r.mu.Unlock()
		return nil, err
	}
	found := -1
	for i := range b.Items {
		if b.Items[i].ID == topicID {
			found = i
			break
		}
	}
	if found < 0 {
		r.mu.Unlock()
		return nil, notFound("找不到对应选题条目")
	}
	it := b.Items[found]
	if len(it.PlanSlides) >= 20 {
		r.mu.Unlock()
		return nil, bad("单篇最多支持 20 镜，已达上限")
	}
	insertAt := afterIndex + 1
	if insertAt < 0 {
		insertAt = 0
	}
	if insertAt > len(it.PlanSlides) {
		insertAt = len(it.PlanSlides)
	}
	defer r.trackSingleOpLocked(batchID)()
	snap := *b
	snap.Items = append([]BatchTopicItem(nil), b.Items...)
	snap.Items[found].PlanSlides = append([]BatchSlidePlan(nil), it.PlanSlides...)
	r.mu.Unlock()

	var prevSlide, nextSlide *BatchSlidePlan
	if insertAt-1 >= 0 && insertAt-1 < len(snap.Items[found].PlanSlides) {
		s := snap.Items[found].PlanSlides[insertAt-1]
		prevSlide = &s
	}
	if insertAt >= 0 && insertAt < len(snap.Items[found].PlanSlides) {
		s := snap.Items[found].PlanSlides[insertAt]
		nextSlide = &s
	}

	var newSlide BatchSlidePlan
	if strings.EqualFold(strings.TrimSpace(mode), "ai") {
		var genErr error
		newSlide, genErr = r.generateInsertedSlide(ctx, &snap, found, insertAt, prevSlide, nextSlide, strings.TrimSpace(instruction))
		if genErr != nil {
			return nil, genErr
		}
	} else {
		base := cloneSlideAssetsFromNeighbor(prevSlide)
		if prevSlide == nil && nextSlide != nil {
			base = cloneSlideAssetsFromNeighbor(nextSlide)
		}
		base.Index = insertAt
		base.Title = fmt.Sprintf("新增第%d镜", insertAt+1)
		base.Theme = firstStr(strings.TrimSpace(instruction), "请填写本镜的具体人物动作、地点与画面情节…")
		base.ThemeEdited = strings.TrimSpace(instruction) != ""
		newSlide = base
	}

	updated, uErr := r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, target *BatchTopicItem) {
		pos := insertAt
		if pos < 0 {
			pos = 0
		}
		if pos > len(target.PlanSlides) {
			pos = len(target.PlanSlides)
		}
		next := make([]BatchSlidePlan, 0, len(target.PlanSlides)+1)
		next = append(next, target.PlanSlides[:pos]...)
		next = append(next, newSlide)
		next = append(next, target.PlanSlides[pos:]...)
		for i := range next {
			next[i].Index = i
		}
		target.PlanSlides = next
		target.ImageCount = len(next)
		if target.Status == "done" {
			target.Status = "partial"
		}
	})
	if uErr != nil {
		return nil, uErr
	}
	out := r.summaryView(updated)
	out["slide"] = newSlide
	out["topicId"] = topicID
	out["slideIndex"] = insertAt
	return out, nil
}

func (r *XHSBatchRunner) generateInsertedSlide(
	ctx context.Context,
	b *XHSBatchDoc,
	idx, insertAt int,
	prevSlide, nextSlide *BatchSlidePlan,
	instruction string,
) (BatchSlidePlan, error) {
	it := b.Items[idx]
	var sys strings.Builder
	sys.WriteString("你是资深漫画与图文分镜导演。用户希望在现有分镜序列的指定位置**插入 1 镜全新过渡/补充镜头**。\n")
	sys.WriteString("硬性要求：\n")
	sys.WriteString("1. 新插入的镜头必须自然承接【上一镜】并顺畅引出【下一镜】，严禁剧情重复或时间线倒退。\n")
	sys.WriteString("2. **单张自包含铁律**：生图模型看不到前后镜，theme 必须写 40~90 字，点明具体人物名与衣着特征（严禁裸代词「他/她/两人」）、具体时间地点、可被画出来的动作神态与关键物件。\n")
	sys.WriteString("3. 严格只输出一个 JSON 对象，不要包含 Markdown 代码块或任何额外解释：\n")
	sys.WriteString(`{"slide":{"role":"body","visualKind":"comic_panel","title":"简短镜名","theme":"40~90字自包含画面动作描述","layout":"SB-006","characterIds":["char_1"],"propIds":[],"sceneId":"scene_1"}}`)

	var user strings.Builder
	user.WriteString("【本篇标题】" + it.Topic + "\n")
	if b.NovelBible != nil {
		user.WriteString("【可选资产 ID】人物：")
		var cList []string
		for _, c := range b.NovelBible.Characters {
			cList = append(cList, c.ID+"("+c.Name+")")
		}
		user.WriteString(strings.Join(cList, ", ") + "；场景：")
		var sList []string
		for _, sc := range b.NovelBible.Scenes {
			sList = append(sList, sc.ID+"("+sc.Name+")")
		}
		user.WriteString(strings.Join(sList, ", ") + "\n")
	}
	user.WriteString(fmt.Sprintf("【插入位置】第 %d 镜（插入后总镜数 %d）\n", insertAt+1, len(it.PlanSlides)+1))
	if prevSlide != nil {
		user.WriteString(fmt.Sprintf("【紧邻上一镜 P%d】%s：%s\n", insertAt, firstStr(prevSlide.Title, "上一镜"), firstNRunes(slideUnifiedTheme(*prevSlide), 200)))
	}
	if nextSlide != nil {
		user.WriteString(fmt.Sprintf("【紧邻下一镜 P%d】%s：%s\n", insertAt+2, firstStr(nextSlide.Title, "下一镜"), firstNRunes(slideUnifiedTheme(*nextSlide), 200)))
	}
	if stratBlock := buildStoryboardStrategyPromptBlock(b.StoryboardStrategy); stratBlock != "" {
		user.WriteString(stratBlock)
	}
	if instruction != "" {
		user.WriteString("【用户插入要求（最高优先级）】" + instruction + "\n")
	}

	chatRes, err := r.s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:   strings.TrimSpace(b.CopyConfig.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys.String(),
		SkillIDs:   b.PlanSkillIDs,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
		JSONMode:   true,
	})
	if err != nil {
		return BatchSlidePlan{}, err
	}
	raw := strings.TrimSpace(asString(chatRes["text"]))
	cand := stripJSONCandidate(raw)
	var wrapper struct {
		Slide *BatchSlidePlan `json:"slide"`
	}
	var picked BatchSlidePlan
	if json.Unmarshal([]byte(cand), &wrapper) == nil && wrapper.Slide != nil {
		picked = *wrapper.Slide
	} else {
		_ = json.Unmarshal([]byte(cand), &picked)
	}
	base := cloneSlideAssetsFromNeighbor(prevSlide)
	if prevSlide == nil && nextSlide != nil {
		base = cloneSlideAssetsFromNeighbor(nextSlide)
	}
	theme := firstStr(strings.TrimSpace(slideUnifiedTheme(picked)), strings.TrimSpace(instruction))
	if theme == "" {
		return BatchSlidePlan{}, bad("模型未返回有效的新增分镜内容，请重试")
	}
	base.Index = insertAt
	base.Role = firstStr(strings.TrimSpace(picked.Role), "body")
	base.VisualKind = firstStr(strings.TrimSpace(picked.VisualKind), base.VisualKind, "comic_panel")
	base.Title = firstStr(strings.TrimSpace(picked.Title), fmt.Sprintf("过渡第%d镜", insertAt+1))
	base.Theme = theme
	base.ThemeEdited = true
	if l := strings.TrimSpace(picked.Layout); l != "" {
		base.Layout = l
	}
	if len(picked.CharacterIDs) > 0 {
		base.CharacterIDs = picked.CharacterIDs
	}
	if len(picked.PropIDs) > 0 {
		base.PropIDs = picked.PropIDs
	}
	if strings.TrimSpace(picked.SceneID) != "" {
		base.SceneID = strings.TrimSpace(picked.SceneID)
	}
	return base, nil
}

func (r *XHSBatchRunner) SplitSlide(ctx context.Context, batchID, topicID string, slideIdx int, instruction string) (map[string]any, error) {
	r.mu.Lock()
	if _, running := r.active[batchID]; running {
		r.mu.Unlock()
		return nil, bad("请先暂停当前批跑任务，再拆分分镜")
	}
	b, err := r.loadDoc(batchID)
	if err != nil {
		r.mu.Unlock()
		return nil, err
	}
	found := -1
	for i := range b.Items {
		if b.Items[i].ID == topicID {
			found = i
			break
		}
	}
	if found < 0 {
		r.mu.Unlock()
		return nil, notFound("找不到对应选题条目")
	}
	it := b.Items[found]
	if slideIdx < 0 || slideIdx >= len(it.PlanSlides) {
		r.mu.Unlock()
		return nil, bad("分镜页码超出范围")
	}
	if len(it.PlanSlides) >= 20 {
		r.mu.Unlock()
		return nil, bad("单篇最多支持 20 镜，已达上限")
	}
	if it.PlanSlides[slideIdx].Locked {
		r.mu.Unlock()
		return nil, bad("该镜已锁定，请先解锁后再拆分")
	}
	defer r.trackSingleOpLocked(batchID)()
	snap := *b
	snap.Items = append([]BatchTopicItem(nil), b.Items...)
	snap.Items[found].PlanSlides = append([]BatchSlidePlan(nil), it.PlanSlides...)
	orig := it.PlanSlides[slideIdx]
	r.mu.Unlock()

	var sys strings.Builder
	sys.WriteString("你是资深漫画与图文分镜导演。请将下方【原分镜】平滑拆分为前后连贯的 **2 镜**（上半拍动作/铺垫 → 下半拍反应/爆发），每镜 40~90 字且严格单张自包含（写齐具体人物名、地点与动作，严禁裸代词）。\n")
	sys.WriteString(`严格只输出 JSON 对象：{"slides":[{"title":"镜1短名","theme":"第1镜自包含描述","layout":"SB-006"},{"title":"镜2短名","theme":"第2镜自包含描述","layout":"SB-003"}]}`)

	var user strings.Builder
	user.WriteString("【本篇标题】" + snap.Items[found].Topic + "\n")
	user.WriteString(fmt.Sprintf("【原分镜 P%d】%s：%s\n", slideIdx+1, firstStr(orig.Title, fmt.Sprintf("P%d", slideIdx+1)), slideUnifiedTheme(orig)))
	if slideIdx > 0 {
		user.WriteString("【上一镜参考】" + firstNRunes(slideUnifiedTheme(snap.Items[found].PlanSlides[slideIdx-1]), 140) + "\n")
	}
	if slideIdx+1 < len(snap.Items[found].PlanSlides) {
		user.WriteString("【下一镜参考】" + firstNRunes(slideUnifiedTheme(snap.Items[found].PlanSlides[slideIdx+1]), 140) + "\n")
	}
	if stratBlock := buildStoryboardStrategyPromptBlock(snap.StoryboardStrategy); stratBlock != "" {
		user.WriteString(stratBlock)
	}
	if strings.TrimSpace(instruction) != "" {
		user.WriteString("【用户拆分要求】" + strings.TrimSpace(instruction) + "\n")
	}

	var pair []BatchSlidePlan
	chatRes, err := r.s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:   strings.TrimSpace(snap.CopyConfig.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys.String(),
		SkillIDs:   snap.PlanSkillIDs,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
		JSONMode:   true,
	})
	if err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(asString(chatRes["text"]))
	var parsed struct {
		Slides []BatchSlidePlan `json:"slides"`
	}
	_ = json.Unmarshal([]byte(stripJSONCandidate(raw)), &parsed)
	for i := 0; i < 2; i++ {
		sl := cloneSlideAssetsFromNeighbor(&orig)
		if i == 0 {
			sl.Role = orig.Role
		} else {
			sl.Role = "body"
		}
		if i < len(parsed.Slides) && strings.TrimSpace(slideUnifiedTheme(parsed.Slides[i])) != "" {
			sl.Title = firstStr(strings.TrimSpace(parsed.Slides[i].Title), fmt.Sprintf("%s(%d)", firstStr(orig.Title, "分镜"), i+1))
			sl.Theme = strings.TrimSpace(slideUnifiedTheme(parsed.Slides[i]))
			if l := strings.TrimSpace(parsed.Slides[i].Layout); l != "" {
				sl.Layout = l
			}
		} else {
			sl.Title = fmt.Sprintf("%s(%d)", firstStr(orig.Title, "分镜"), i+1)
			sl.Theme = slideUnifiedTheme(orig)
		}
		sl.ThemeEdited = true
		pair = append(pair, sl)
	}

	updated, uErr := r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, target *BatchTopicItem) {
		if slideIdx < 0 || slideIdx >= len(target.PlanSlides) {
			return
		}
		next := make([]BatchSlidePlan, 0, len(target.PlanSlides)+1)
		next = append(next, target.PlanSlides[:slideIdx]...)
		next = append(next, pair...)
		next = append(next, target.PlanSlides[slideIdx+1:]...)
		for i := range next {
			next[i].Index = i
		}
		target.PlanSlides = next
		target.ImageCount = len(next)
		if target.Status == "done" {
			target.Status = "partial"
		}
	})
	if uErr != nil {
		return nil, uErr
	}
	out := r.summaryView(updated)
	out["slides"] = pair
	out["topicId"] = topicID
	out["slideIndex"] = slideIdx
	return out, nil
}

func (r *XHSBatchRunner) BatchPatchSlidePrompts(
	ctx context.Context,
	batchID, topicID string,
	slideIndices []int,
	instruction, targetMode string,
	skipLocked bool,
) (map[string]any, error) {
	instr := strings.TrimSpace(instruction)
	if instr == "" {
		return nil, bad("请填写批量微调要求")
	}
	r.mu.Lock()
	if _, running := r.active[batchID]; running {
		r.mu.Unlock()
		return nil, bad("请先暂停当前批跑任务，再批量微调提示词")
	}
	b, err := r.loadDoc(batchID)
	if err != nil {
		r.mu.Unlock()
		return nil, err
	}
	found := -1
	for i := range b.Items {
		if b.Items[i].ID == topicID {
			found = i
			break
		}
	}
	if found < 0 {
		r.mu.Unlock()
		return nil, notFound("找不到对应选题条目")
	}
	it := b.Items[found]
	if len(it.PlanSlides) == 0 {
		r.mu.Unlock()
		return nil, bad("当前篇目尚未规划分镜")
	}

	idxSet := make(map[int]bool)
	if len(slideIndices) == 0 {
		for i := range it.PlanSlides {
			idxSet[i] = true
		}
	} else {
		for _, si := range slideIndices {
			if si >= 0 && si < len(it.PlanSlides) {
				idxSet[si] = true
			}
		}
	}
	var targets []int
	for i := 0; i < len(it.PlanSlides); i++ {
		if !idxSet[i] {
			continue
		}
		if skipLocked && it.PlanSlides[i].Locked {
			continue
		}
		targets = append(targets, i)
	}
	sort.Ints(targets)
	if len(targets) == 0 {
		r.mu.Unlock()
		return nil, bad("没有可修改的未锁定分镜（请先勾选分镜或取消锁定）")
	}

	defer r.trackSingleOpLocked(batchID)()
	snap := *b
	snap.Items = append([]BatchTopicItem(nil), b.Items...)
	snap.Items[found].PlanSlides = append([]BatchSlidePlan(nil), it.PlanSlides...)
	r.mu.Unlock()

	var sys strings.Builder
	sys.WriteString("你是资深漫画分镜提示词精修导演。请严格按【批量微调指令】修改下方指定页码的分镜文案/提示词。\n")
	sys.WriteString("硬性要求：\n")
	sys.WriteString("1. 只修订列出页码的文案/画面描述，严禁改变剧情顺序、角色身份或遗漏原有关键道具/情节，保持每镜单张自包含（严禁裸代词）。\n")
	sys.WriteString("2. 严格只输出一个 JSON 对象，key 为 patches 数组，每项包含 index（原始 0-based 页码）和 text（修订后的完整文本）：\n")
	sys.WriteString(`{"patches":[{"index":0,"text":"修订后的完整文本"}]}`)

	var user strings.Builder
	user.WriteString("【本篇标题】" + snap.Items[found].Topic + "\n")
	user.WriteString("【批量微调指令（最高优先级）】" + instr + "\n\n【待修订分镜列表】\n")
	modeLow := strings.ToLower(strings.TrimSpace(targetMode))
	for _, si := range targets {
		sl := snap.Items[found].PlanSlides[si]
		srcText := slideUnifiedTheme(sl)
		kindLabel := "主题"
		if modeLow == "prompt" || (modeLow != "theme" && strings.TrimSpace(sl.PromptOverride) != "") {
			if strings.TrimSpace(sl.PromptOverride) != "" {
				srcText = strings.TrimSpace(sl.PromptOverride)
				kindLabel = "自定义出图提示词"
			}
		}
		user.WriteString(fmt.Sprintf("- index=%d (P%d · %s)：%s\n", si, si+1, kindLabel, srcText))
	}

	chatRes, err := r.s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:   strings.TrimSpace(snap.CopyConfig.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys.String(),
		Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
		JSONMode:   true,
	})
	if err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(asString(chatRes["text"]))
	var parsed struct {
		Patches []struct {
			Index int    `json:"index"`
			Text  string `json:"text"`
		} `json:"patches"`
	}
	if err := json.Unmarshal([]byte(stripJSONCandidate(raw)), &parsed); err != nil || len(parsed.Patches) == 0 {
		return nil, bad("模型未返回有效的批量修订结果，请重试")
	}

	patchByIdx := make(map[int]string, len(parsed.Patches))
	allowed := make(map[int]bool, len(targets))
	for _, si := range targets {
		allowed[si] = true
	}
	for _, p := range parsed.Patches {
		if !allowed[p.Index] {
			continue
		}
		if t := strings.TrimSpace(p.Text); t != "" {
			patchByIdx[p.Index] = t
		}
	}
	if len(patchByIdx) == 0 {
		return nil, bad("未匹配到需要修订的分镜，请重试")
	}

	updatedCount := 0
	updated, uErr := r.updateItem(batchID, topicID, func(_ *XHSBatchDoc, target *BatchTopicItem) {
		for si, nextText := range patchByIdx {
			if si < 0 || si >= len(target.PlanSlides) {
				continue
			}
			sl := &target.PlanSlides[si]
			if skipLocked && sl.Locked {
				continue
			}
			if modeLow == "prompt" || (modeLow != "theme" && strings.TrimSpace(sl.PromptOverride) != "") {
				sl.PromptOverride = nextText
			} else {
				sl.Theme = nextText
				sl.ThemeEdited = true
			}
			updatedCount++
		}
	})
	if uErr != nil {
		return nil, uErr
	}
	out := r.summaryView(updated)
	out["updatedCount"] = updatedCount
	out["topicId"] = topicID
	return out, nil
}
