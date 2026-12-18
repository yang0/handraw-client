package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/yang0/handraw-client/internal/providers"
)

type canvasSlotFillRequest struct {
	PresetID       string `json:"presetId"`
	Topic          string `json:"topic"`
	CharacterCount int    `json:"characterCount"`
	PageCount      int    `json:"pageCount"`
	Ratio          string `json:"ratio"`
	Platform       string `json:"platform"`
	ModelRef       string `json:"modelRef"`
}

type canvasSlotCharacter struct {
	Name       string `json:"name"`
	Appearance string `json:"appearance"`
}

type canvasSlotPage struct {
	Topic  string `json:"topic"`
	Copy   string `json:"copy"`
	Layout string `json:"layout,omitempty"`
}

type canvasSlotPersona struct {
	Name     string `json:"name"`
	Niche    string `json:"niche"`
	Audience string `json:"audience"`
	Tone     string `json:"tone"`
	Pillars  string `json:"pillars"`
	Taboos   string `json:"taboos"`
}

type canvasSlotFillResult struct {
	Title           string                `json:"title"`
	Characters      []canvasSlotCharacter `json:"characters"`
	Pages           []canvasSlotPage      `json:"pages"`
	Persona         *canvasSlotPersona    `json:"persona,omitempty"`
	CopyRequirement string                `json:"copyRequirement,omitempty"`
}

type canvasIntentRoute struct {
	PresetID       string `json:"presetId"`
	Topic          string `json:"topic"`
	CharacterCount int    `json:"characterCount"`
	PageCount      int    `json:"pageCount"`
	PortraitView   string `json:"portraitView"`
	Ratio          string `json:"ratio"`
	IncludeCopy    bool   `json:"includeCopy"`
	Platform       string `json:"platform"`
	StyleCount     int    `json:"styleCount"`
	Reply          string `json:"reply,omitempty"`
}

var (
	validCanvasPresetIDs = map[string]bool{
		"single_poster": true,
		"single_post":   true,
		"role_series":   true,
		"sticker_pack":  true,
		"style_matrix":  true,
		"xhs_batch":     true,
		"novel_promo":   true,
	}
	safeFillLayouts = []string{
		"SC-001", "IG-007", "SC-010", "IG-003", "SC-020", "SC-007",
		"IG-008", "SC-025", "SC-024", "IG-032", "SC-005", "SC-023",
	}
	defaultFillEmotions = []string{
		"开心比心", "加油打气", "谢谢老板", "收到没问题",
		"害羞捂脸", "委屈巴巴", "无语扶额", "惊呆了",
		"晚安睡觉", "早安问候", "哈哈大笑", "摸鱼喝茶",
	}
)

func clampCanvasSlotFillReq(req *canvasSlotFillRequest) {
	req.PresetID = strings.TrimSpace(req.PresetID)
	if !validCanvasPresetIDs[req.PresetID] {
		req.PresetID = "single_post"
	}
	req.Topic = strings.TrimSpace(req.Topic)
	if req.CharacterCount < 0 {
		req.CharacterCount = 0
	} else if req.CharacterCount > 6 {
		req.CharacterCount = 6
	}
	if req.PageCount < 1 {
		req.PageCount = 1
	} else if req.PageCount > 24 {
		req.PageCount = 24
	}
	if req.PresetID == "single_poster" {
		req.PageCount = 1
	} else if req.PresetID == "xhs_batch" && req.PageCount > 20 {
		req.PageCount = 20
	} else if req.PresetID == "style_matrix" && req.PageCount > 10 {
		req.PageCount = 10
	}
	req.Ratio = strings.TrimSpace(req.Ratio)
	if req.Ratio == "" {
		req.Ratio = "3:4"
	}
	req.Platform = strings.TrimSpace(req.Platform)
	if req.Platform == "" {
		req.Platform = "xiaohongshu"
	}
}

func buildFallbackSlotFill(req canvasSlotFillRequest) canvasSlotFillResult {
	cleanT := extractCleanTitle(req.Topic, 16)
	if cleanT == "" {
		cleanT = req.Topic
	}
	if cleanT == "" {
		cleanT = "新画布工作流"
	}
	res := canvasSlotFillResult{
		Title:      cleanT,
		Characters: make([]canvasSlotCharacter, 0, req.CharacterCount),
		Pages:      make([]canvasSlotPage, 0, req.PageCount),
	}
	for i := 0; i < req.CharacterCount; i++ {
		name := "主角"
		if req.CharacterCount == 2 {
			if i == 0 {
				name = "角色 A"
			} else {
				name = "角色 B"
			}
		} else if req.CharacterCount > 2 {
			name = fmt.Sprintf("角色 %d", i+1)
		}
		res.Characters = append(res.Characters, canvasSlotCharacter{
			Name:       name,
			Appearance: "",
		})
	}
	if req.PresetID == "xhs_batch" {
		res.Persona = &canvasSlotPersona{
			Name:  cleanT + "博主",
			Niche: req.Topic,
			Tone:  "干货种草",
		}
		topicCnt := 4
		for i := 0; i < topicCnt; i++ {
			res.Pages = append(res.Pages, canvasSlotPage{
				Topic: fmt.Sprintf("%s · 选题 %d", cleanT, i+1),
				Copy:  "补充本篇切入角度",
			})
		}
		return res
	}
	if req.PresetID == "sticker_pack" {
		for i := 0; i < req.PageCount; i++ {
			emo := defaultFillEmotions[i%len(defaultFillEmotions)]
			res.Pages = append(res.Pages, canvasSlotPage{
				Topic: fmt.Sprintf("%s，表情动作「%s」，干净浅色背景", cleanT, emo),
				Copy:  emo,
			})
		}
		return res
	}
	for i := 0; i < req.PageCount; i++ {
		t := cleanT
		if req.PageCount > 1 {
			t = fmt.Sprintf("%s（第 %d 页）", cleanT, i+1)
		}
		res.Pages = append(res.Pages, canvasSlotPage{
			Topic:  t,
			Copy:   "",
			Layout: safeFillLayouts[i%len(safeFillLayouts)],
		})
	}
	return res
}

func (s *Server) validLayoutCodeSet() map[string]bool {
	out := make(map[string]bool, 64)
	for _, code := range safeFillLayouts {
		out[code] = true
	}
	if p := s.Pack(); p != nil {
		for _, l := range p.Layouts {
			if c := strings.TrimSpace(l.ID); c != "" {
				out[c] = true
			}
		}
	}
	return out
}

func stripLeadingPageTag(s string) string {
	t := strings.TrimSpace(s)
	for _, pref := range []string{"封面：", "封面:", "封面主视觉：", "开头吸引画面：", "结尾总结卡："} {
		t = strings.TrimPrefix(t, pref)
	}
	return strings.TrimSpace(t)
}

func (s *Server) normalizeSlotFillResult(req canvasSlotFillRequest, raw *canvasSlotFillResult) canvasSlotFillResult {
	fb := buildFallbackSlotFill(req)
	if raw == nil {
		return fb
	}
	out := canvasSlotFillResult{
		Title:           strings.TrimSpace(raw.Title),
		Characters:      make([]canvasSlotCharacter, 0, req.CharacterCount),
		Pages:           make([]canvasSlotPage, 0, req.PageCount),
		CopyRequirement: strings.TrimSpace(raw.CopyRequirement),
	}
	if out.Title == "" {
		out.Title = fb.Title
	}
	if len([]rune(out.Title)) > 20 {
		out.Title = string([]rune(out.Title)[:20])
	}

	for i := 0; i < req.CharacterCount; i++ {
		ch := fb.Characters[i]
		if i < len(raw.Characters) {
			if n := strings.TrimSpace(raw.Characters[i].Name); n != "" {
				ch.Name = n
			}
			if a := strings.TrimSpace(raw.Characters[i].Appearance); a != "" {
				ch.Appearance = a
			}
		}
		out.Characters = append(out.Characters, ch)
	}

	targetPages := len(fb.Pages)
	validLayouts := s.validLayoutCodeSet()
	for i := 0; i < targetPages; i++ {
		pg := fb.Pages[i]
		if i < len(raw.Pages) {
			if t := stripLeadingPageTag(raw.Pages[i].Topic); t != "" {
				pg.Topic = t
			}
			if c := strings.TrimSpace(raw.Pages[i].Copy); c != "" {
				pg.Copy = c
			}
			if l := strings.TrimSpace(raw.Pages[i].Layout); l != "" && validLayouts[l] {
				pg.Layout = l
			}
		}
		if req.PresetID == "sticker_pack" || req.PresetID == "style_matrix" || req.PresetID == "xhs_batch" {
			pg.Layout = ""
		} else if !validLayouts[pg.Layout] {
			pg.Layout = safeFillLayouts[i%len(safeFillLayouts)]
		}
		out.Pages = append(out.Pages, pg)
	}

	if req.PresetID == "xhs_batch" {
		p := fb.Persona
		if raw.Persona != nil {
			if v := strings.TrimSpace(raw.Persona.Name); v != "" {
				p.Name = v
			}
			if v := strings.TrimSpace(raw.Persona.Niche); v != "" {
				p.Niche = v
			}
			if v := strings.TrimSpace(raw.Persona.Audience); v != "" {
				p.Audience = v
			}
			if v := strings.TrimSpace(raw.Persona.Tone); v != "" {
				p.Tone = v
			}
			if v := strings.TrimSpace(raw.Persona.Pillars); v != "" {
				p.Pillars = v
			}
			if v := strings.TrimSpace(raw.Persona.Taboos); v != "" {
				p.Taboos = v
			}
		}
		out.Persona = p
	}
	return out
}

func buildCanvasSlotFillPrompt(req canvasSlotFillRequest) string {
	var modeHint string
	switch req.PresetID {
	case "sticker_pack":
		modeHint = fmt.Sprintf("pages 请严格输出 %d 个日常高频表情包（topic 写动作神态与干净浅色背景，copy 写 2~5 字表情配文，layout 留空）。", req.PageCount)
	case "style_matrix":
		modeHint = fmt.Sprintf("pages 请严格输出 %d 个适合横评不同手绘画风的画面主题（topic 只写叙事内容，copy 与 layout 留空）。", req.PageCount)
	case "xhs_batch":
		modeHint = "同时输出 persona（name/niche/audience/tone/pillars/taboos）；pages 请严格输出 4 条差异化初始选题（topic 写高吸引标题，copy 写切入角度，layout 留空）。"
	default:
		modeHint = fmt.Sprintf("pages 请严格输出 %d 页连续推进的图文分镜（topic 只写叙事内容或核心要点，不写镜头构图与留白；copy 写精炼画面文案；不要写「封面：」前缀；layout 从 SC-001/IG-007/SC-010/IG-003/SC-020/SC-007/IG-008/SC-025/SC-024/SC-005 中按每页定位挑选，勿全部重复同一编号）。", req.PageCount)
	}
	charHint := "characters 必须为空数组 []。"
	if req.CharacterCount > 0 {
		charHint = fmt.Sprintf("characters 必须严格输出 %d 条独立角色（一角一条，绝不能把 2 个角色写在同一条里），每条含简短 name 与 30~60 字可直接生图的单人外貌穿搭 appearance。", req.CharacterCount)
	}
	return fmt.Sprintf(`你只需为已锁定的画布模板填充纯内容，严格只输出一个 JSON 对象（不要输出 nodes、edges 或坐标）：
{
  "title": "6~16字精炼标题",
  "characters": [{"name":"角色名","appearance":"30~60字单人五官发型与标志穿搭"}],
  "pages": [{"topic":"叙事内容","copy":"精炼文案","layout":"SC-001"}],
  "persona": {"name":"","niche":"","audience":"","tone":"","pillars":"","taboos":""},
  "copyRequirement": "一句话说明配文语气与互动方向"
}
规则：
1. 主题：「%s」（预置类型：%s，画幅：%s，平台：%s）。
2. %s
3. %s
4. 若预置不是 xhs_batch，persona 省略或留空。`, req.Topic, req.PresetID, req.Ratio, req.Platform, charHint, modeHint)
}

func (s *Server) fillCanvasPresetSlots(ctx context.Context, req canvasSlotFillRequest) (canvasSlotFillResult, bool, string) {
	clampCanvasSlotFillReq(&req)
	if req.Topic == "" {
		return buildFallbackSlotFill(req), false, ""
	}
	prompt := buildCanvasSlotFillPrompt(req)
	chatRes, err := s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:   strings.TrimSpace(req.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     "你是精炼的内容策划助手，严格按要求只输出合法 JSON，不输出任何多余说明。",
		Messages:   []providers.ChatMessage{{Role: "user", Content: prompt}},
		JSONMode:   true,
	})
	if err != nil {
		return buildFallbackSlotFill(req), true, strings.TrimSpace(err.Error())
	}
	rawText := strings.TrimSpace(asString(chatRes["text"]))
	cand := extractJSON(rawText)
	if cand == "" {
		return buildFallbackSlotFill(req), true, "AI 未返回有效 JSON"
	}
	var parsed canvasSlotFillResult
	if err := json.Unmarshal([]byte(cand), &parsed); err != nil {
		return buildFallbackSlotFill(req), true, "AI 返回 JSON 解析失败"
	}
	return s.normalizeSlotFillResult(req, &parsed), false, ""
}

// POST /api/canvas/architect/fill (#644)
func (s *Server) canvasArchitectFill(w http.ResponseWriter, r *http.Request) (any, error) {
	var req canvasSlotFillRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	clampCanvasSlotFillReq(&req)
	if req.Topic == "" {
		return map[string]any{
			"ok":       true,
			"fill":     buildFallbackSlotFill(req),
			"degraded": false,
		}, nil
	}
	fill, degraded, aiErr := s.fillCanvasPresetSlots(r.Context(), req)
	resp := map[string]any{
		"ok":       true,
		"fill":     fill,
		"degraded": degraded,
	}
	if aiErr != "" {
		resp["aiError"] = aiErr
	}
	return resp, nil
}

// classifyCanvasArchitectIntent performs a tiny (~120 token) Stage-1 intent
// classification so standard user requests route to deterministic preset
// skeletons instead of asking weak LLMs to invent raw node/edge JSON (#644).
func (s *Server) classifyCanvasArchitectIntent(ctx context.Context, userPrompt, modelRef string) (*canvasIntentRoute, bool) {
	sys := `你是画布工作流意图路由器。根据用户输入，严格只输出一个 JSON 对象：
{
  "presetId": "single_poster | single_post | role_series | sticker_pack | style_matrix | xhs_batch | novel_promo | custom",
  "topic": "提炼后的核心主题（若用户完全没给主题则留空）",
  "characterCount": 0,
  "pageCount": 6,
  "portraitView": "three_view 或 four_view",
  "ratio": "3:4 | 16:9 | 1:1 | 9:16",
  "includeCopy": true,
  "platform": "xiaohongshu | wechat | douyin | moments",
  "styleCount": 3
}
选型规则：
- single_poster：只要 1 张图（封面、海报、单张插画）。
- single_post：单篇多页图文笔记（默认 includeCopy=true；纯干货无固定主角时 characterCount=0）。
- role_series：固定角色多场景连载/绘本/情侣故事（情侣/双人/母女/夫妻等 characterCount=2）。
- sticker_pack：角色表情包一套（ratio="1:1"，pageCount 6/8/12）。
- style_matrix：对比/横评多种画风（styleCount 2~4）。
- xhs_batch：批量做多篇/运营账号矩阵。
- novel_promo：小说推文/漫剧/动态漫视频。
- custom：需要复杂自定义多分支、特殊 combine 融合或无法归入以上 7 类时。`
	chatRes, err := s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:   strings.TrimSpace(modelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userPrompt}},
		JSONMode:   true,
	})
	if err != nil {
		return nil, false
	}
	cand := extractJSON(strings.TrimSpace(asString(chatRes["text"])))
	if cand == "" {
		return nil, false
	}
	var route canvasIntentRoute
	if err := json.Unmarshal([]byte(cand), &route); err != nil {
		return nil, false
	}
	route.PresetID = strings.TrimSpace(route.PresetID)
	if !validCanvasPresetIDs[route.PresetID] {
		return nil, false
	}
	route.Topic = strings.TrimSpace(route.Topic)
	if route.PresetID != "novel_promo" && route.Topic == "" {
		return nil, false
	}
	if route.PortraitView != "four_view" {
		route.PortraitView = "three_view"
	}
	if route.Ratio == "" {
		switch route.PresetID {
		case "single_poster":
			route.Ratio = "16:9"
		case "sticker_pack":
			route.Ratio = "1:1"
		default:
			route.Ratio = "3:4"
		}
	}
	if route.Platform == "" {
		route.Platform = "xiaohongshu"
	}
	if route.StyleCount < 2 || route.StyleCount > 8 {
		route.StyleCount = 3
	}
	return &route, true
}
