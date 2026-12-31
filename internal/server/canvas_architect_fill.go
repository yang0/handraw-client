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
	PresetID       string   `json:"presetId"`
	Topic          string   `json:"topic"`
	SourceContent  string   `json:"sourceContent,omitempty"`
	CharacterCount int      `json:"characterCount"`
	PageCount      int      `json:"pageCount"`
	Ratio          string   `json:"ratio"`
	Platform       string   `json:"platform"`
	ModelRef       string   `json:"modelRef"`
	Layouts        []string `json:"layouts,omitempty"`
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
		"single_poster":   true,
		"single_post":     true,
		"role_series":     true,
		"sticker_pack":    true,
		"style_matrix":    true,
		"ecommerce_batch": true,
		"xhs_batch":       true,
		"novel_promo":     true,
		"wallpaper_suite": true,
		"image_fission":   true,
	}
	safeFillLayouts = []string{
		"SC-001", "IG-007", "SC-010", "IG-003", "SC-020", "SC-007",
		"IG-008", "SC-025", "SC-024", "IG-032", "SC-005", "SC-023",
	}
	safeStoryLayouts = []string{
		"SB-006", "SC-025", "SB-003", "SB-007", "SC-005", "SB-002", "SC-007", "SC-024",
	}
	safeEcommerceLayouts = []string{
		"EC-001", "EC-005", "EC-009", "EC-010", "EC-003", "EC-008",
		"EC-006", "EC-007", "EC-012", "EC-013", "EC-002", "EC-004",
	}
	comicOrStoryKeywords = []string{
		"漫画", "漫剧", "条漫", "四格", "多格", "绘本", "连载", "故事", "分镜", "剧情",
	}
	defaultFillEmotions = []string{
		"开心比心", "加油打气", "谢谢老板", "收到没问题",
		"害羞捂脸", "委屈巴巴", "无语扶额", "惊呆了",
		"晚安睡觉", "早安问候", "哈哈大笑", "摸鱼喝茶",
	}
)

func isWallpaperSuitePrompt(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	if low == "" {
		return false
	}
	hasWallpaper := strings.Contains(s, "壁纸") || strings.Contains(low, "wallpaper")
	if !hasWallpaper {
		return false
	}
	suiteKeywords := []string{
		"五件套", "五端", "5件套", "5端", "多设备", "多端", "全套", "套图", "套装", "全家桶",
		"样机", "打包", "精准像素", "平板", "手表", "笔记本", "带鱼屏", "锁屏",
		"desktop", "laptop", "ipad", "watch", "suite", "pack", "mockup", "multi-device",
	}
	for _, kw := range suiteKeywords {
		if strings.Contains(low, kw) {
			return true
		}
	}
	// Also detect combinations like "电脑 + 手机壁纸"
	deviceHits := 0
	for _, dev := range []string{"电脑", "桌面", "pc", "台式", "手机", "iphone", "平板", "pad", "手表", "笔记本", "mac"} {
		if strings.Contains(low, dev) {
			deviceHits++
		}
	}
	return deviceHits >= 2
}

func isImageFissionPrompt(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	if low == "" {
		return false
	}
	fissionKeywords := []string{
		"图片裂变", "一图裂变", "单图裂变", "裂变出图", "裂变工作流", "裂变多张", "图生裂变",
		"同主题裂变", "同风格裂变", "衍生裂变", "fission",
	}
	for _, kw := range fissionKeywords {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return strings.Contains(s, "裂变") && (strings.Contains(s, "图") || strings.Contains(s, "壁纸") || strings.Contains(s, "海报") || strings.Contains(s, "场景"))
}

func isComicOrStoryText(s string) bool {
	for _, kw := range comicOrStoryKeywords {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

func isComicOrStoryFill(req canvasSlotFillRequest) bool {
	return req.PresetID == "role_series" || isComicOrStoryText(req.Topic)
}

func clampCanvasSlotFillReq(req *canvasSlotFillRequest) {
	req.PresetID = strings.TrimSpace(req.PresetID)
	if !validCanvasPresetIDs[req.PresetID] {
		req.PresetID = "single_post"
	}
	req.Topic = strings.TrimSpace(req.Topic)
	req.SourceContent = strings.TrimSpace(req.SourceContent)
	if runes := []rune(req.SourceContent); len(runes) > 6000 {
		req.SourceContent = string(runes[:6000])
	}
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
	if req.PresetID == "single_poster" || req.PresetID == "wallpaper_suite" {
		req.CharacterCount = 0
		req.PageCount = 1
	} else if req.PresetID == "image_fission" {
		req.CharacterCount = 0
		if req.PageCount < 2 {
			req.PageCount = 4
		} else if req.PageCount > 12 {
			req.PageCount = 12
		}
	} else if req.PresetID == "xhs_batch" && req.PageCount > 20 {
		req.PageCount = 20
	} else if req.PresetID == "style_matrix" && req.PageCount > 10 {
		req.PageCount = 10
	}
	req.Ratio = strings.TrimSpace(req.Ratio)
	if req.Ratio == "" {
		if req.PresetID == "wallpaper_suite" || req.PresetID == "image_fission" {
			req.Ratio = "16:9"
		} else {
			req.Ratio = "3:4"
		}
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
	if req.PresetID == "wallpaper_suite" {
		req.CharacterCount = 0
		res.Pages = append(res.Pages, canvasSlotPage{
			Topic:  fmt.Sprintf("%s，高清艺术壁纸单张主图，画面完整舒展，光影细腻层次丰富，严禁出现任何文字、水印、LOGO 或设备边框", cleanT),
			Copy:   "",
			Layout: "",
		})
		return res
	}
	if req.PresetID == "image_fission" {
		req.CharacterCount = 0
		fissionAngles := []string{
			"清晨柔和逆光下的开阔远景版本，薄雾与晨露点亮主体氛围，保持源图画风与配色基因",
			"午后温暖晴空下的中景叙事版本，新增细腻环境互动与丰富前景层次，保持源图画风与主题",
			"黄金落日余晖中的戏剧光影版本，长影与暖橘色调增强故事张力，保持源图画风与主题",
			"静谧蓝调黄昏与微光点缀的夜景版本，灯火或星光柔和衬托主体，保持源图画风与主题",
			"微距细节特写视角版本，聚焦核心物件材质与生动局部瞬间，保持源图画风与主题",
			"高空微俯拍全景视角版本，展现更宏大的空间秩序与环境延展，保持源图画风与主题",
		}
		for i := 0; i < req.PageCount; i++ {
			angle := fissionAngles[i%len(fissionAngles)]
			res.Pages = append(res.Pages, canvasSlotPage{
				Topic:  fmt.Sprintf("沿用源图画风与核心元素，围绕「%s」裂变新画面（变体 %d）：%s，纯净高质感画面无水印", cleanT, i+1, angle),
				Copy:   "",
				Layout: "",
			})
		}
		return res
	}
	if req.PresetID == "ecommerce_batch" {
		req.CharacterCount = 0
		for i := 0; i < req.PageCount; i++ {
			lay := safeEcommerceLayouts[i%len(safeEcommerceLayouts)]
			if i < len(req.Layouts) && strings.TrimSpace(req.Layouts[i]) != "" {
				lay = strings.ToUpper(strings.TrimSpace(req.Layouts[i]))
			}
			res.Pages = append(res.Pages, canvasSlotPage{
				Topic:  fmt.Sprintf("%s（第 %d 张电商图 · %s，展示真实光影环境与产品主体细节）", cleanT, i+1, lay),
				Copy:   fmt.Sprintf("%s核心卖点 %d", cleanT, i+1),
				Layout: lay,
			})
		}
		return res
	}
	layoutPool := safeFillLayouts
	if isComicOrStoryFill(req) {
		layoutPool = safeStoryLayouts
	}
	for i := 0; i < req.PageCount; i++ {
		t := cleanT
		if req.PageCount > 1 {
			t = fmt.Sprintf("%s（第 %d 页）", cleanT, i+1)
		}
		res.Pages = append(res.Pages, canvasSlotPage{
			Topic:  t,
			Copy:   "",
			Layout: layoutPool[i%len(layoutPool)],
		})
	}
	return res
}

func (s *Server) validLayoutCodeSet() map[string]bool {
	out := make(map[string]bool, 64)
	for _, code := range safeFillLayouts {
		out[code] = true
	}
	for _, code := range safeStoryLayouts {
		out[code] = true
	}
	for _, code := range safeEcommerceLayouts {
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
	for _, pref := range []string{"封面：", "封面:", "封面图：", "漫画封面：", "故事封面：", "开篇封面：", "封面主视觉：", "开头吸引画面：", "结尾总结卡："} {
		t = strings.TrimPrefix(t, pref)
	}
	return strings.TrimSpace(t)
}

var barePronounTokens = []string{"她", "他", "两人", "二人", "他们", "她们", "对方", "主角", "同上", "如前", "上述"}

func ensureSlotTopicSelfContained(topic, overallTopic string, chars []canvasSlotCharacter) string {
	t := strings.TrimSpace(topic)
	if t == "" {
		return t
	}
	runes := []rune(t)
	hasBarePronoun := false
	for _, tok := range barePronounTokens {
		if strings.Contains(t, tok) {
			hasBarePronoun = true
			break
		}
	}
	mentionsAnyChar := false
	if len(chars) > 0 {
		for _, ch := range chars {
			if n := strings.TrimSpace(ch.Name); n != "" && strings.Contains(t, n) {
				mentionsAnyChar = true
				break
			}
		}
	}
	needsEnrich := len(runes) < 26 || (hasBarePronoun && len(chars) > 0 && !mentionsAnyChar) || (hasBarePronoun && len(runes) < 40)
	if !needsEnrich {
		return t
	}
	var parts []string
	if ot := strings.TrimSpace(overallTopic); ot != "" && !strings.Contains(t, ot) {
		parts = append(parts, "背景主题："+ot)
	}
	if len(chars) > 0 && !mentionsAnyChar {
		var cDescs []string
		for _, ch := range chars {
			name := strings.TrimSpace(ch.Name)
			app := strings.TrimSpace(ch.Appearance)
			if name == "" && app == "" {
				continue
			}
			if app != "" {
				appRunes := []rune(app)
				if len(appRunes) > 36 {
					app = string(appRunes[:36])
				}
				cDescs = append(cDescs, name+"（"+app+"）")
			} else {
				cDescs = append(cDescs, name)
			}
		}
		if len(cDescs) > 0 {
			parts = append(parts, "出场角色："+strings.Join(cDescs, "；"))
		}
	}
	if len(parts) == 0 {
		return t
	}
	return t + "（" + strings.Join(parts, "；") + "）"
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
		if req.PresetID == "sticker_pack" || req.PresetID == "style_matrix" || req.PresetID == "xhs_batch" || req.PresetID == "wallpaper_suite" {
			pg.Layout = ""
			if req.PresetID == "wallpaper_suite" {
				pg.Topic = ensureSlotTopicSelfContained(pg.Topic, req.Topic, nil)
			}
		} else {
			pg.Topic = ensureSlotTopicSelfContained(pg.Topic, req.Topic, out.Characters)
			if req.PresetID == "ecommerce_batch" {
				// Respect explicit user-ordered layout sequence first; otherwise keep valid EC-* or fallback in order (#836).
				if i < len(req.Layouts) && validLayouts[strings.ToUpper(strings.TrimSpace(req.Layouts[i]))] {
					pg.Layout = strings.ToUpper(strings.TrimSpace(req.Layouts[i]))
				} else if !validLayouts[pg.Layout] {
					pg.Layout = safeEcommerceLayouts[i%len(safeEcommerceLayouts)]
				}
			} else if isComicOrStoryFill(req) {
				// Comics/story series never start with a cover card or infographic (#648).
				if !validLayouts[pg.Layout] || pg.Layout == "SC-001" || strings.HasPrefix(pg.Layout, "IG-") {
					pg.Layout = safeStoryLayouts[i%len(safeStoryLayouts)]
				}
			} else if !validLayouts[pg.Layout] {
				pg.Layout = safeFillLayouts[i%len(safeFillLayouts)]
			}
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
		modeHint = fmt.Sprintf("pages 请严格输出 %d 个适合横评不同手绘画风的画面主题（每条 topic 必须完全自包含：写清具体是谁、时间地点、可见动作神态与关键物件，40~80字，禁止裸代词「她/他/两人/主角」；copy 与 layout 留空）。", req.PageCount)
	case "wallpaper_suite":
		modeHint = "这是【壁纸五件套】单张主图试样任务：pages 请严格只输出 1 条精修后的单张高清艺术壁纸主图画面描述（40~80字，写清核心景物、时间光影、色彩氛围与舒展构图，纯净无文字、无水印、无设备边框）；下游 5 个设备尺寸会直接基于定稿后的同一张主图做边缘无缝外扩适配，绝不更换主题。copy 与 layout 留空字符串 \"\"。"
	case "image_fission":
		modeHint = fmt.Sprintf("这是【图片裂变】任务：用户会输入 1 张源图，按指定裂变方向「%s」，请严格输出 %d 条彼此画面内容明确不同、但严格保持源图画风/主色调/核心主题基因的衍生裂变画面提示词（每条 topic 45~90 字，具体写清各自不同的时间/季节/视角/新场景/光影与可见细节，绝不雷同）；copy 与 layout 均留空字符串 \"\"。", strings.TrimSpace(req.Topic), req.PageCount)
	case "ecommerce_batch":
		seq := make([]string, 0, req.PageCount)
		for i := 0; i < req.PageCount; i++ {
			if i < len(req.Layouts) && strings.TrimSpace(req.Layouts[i]) != "" {
				seq = append(seq, strings.ToUpper(strings.TrimSpace(req.Layouts[i])))
			} else {
				seq = append(seq, safeEcommerceLayouts[i%len(safeEcommerceLayouts)])
			}
		}
		modeHint = fmt.Sprintf("这是【电商套图批量出图】任务，用户会提供固定产品参考图，请严格按顺序生成 %d 张差异化电商图，依次对应图型序列：%s。每页 topic（40~90字）必须完全自包含：明确写清商品主体（不要虚构改变商品外观）、本页背景环境、光影质感以及按需出现的过场人物动作与神态（如 EC-001 单品主图干净高级背景、EC-009 生活场景、EC-010 人物使用体验、EC-003 细节材质特写、EC-005 卖点标注等）；copy 写精炼高转化电商卖点文案（可含简短主标+副标）；layout 严格按上述顺序对应填入。", req.PageCount, strings.Join(seq, " → "))
	case "xhs_batch":
		modeHint = "同时输出 persona（name/niche/audience/tone/pillars/taboos）；pages 请严格输出 4 条差异化初始选题（topic 写高吸引标题，copy 写切入角度，layout 留空）。"
	default:
		if isComicOrStoryFill(req) {
			modeHint = fmt.Sprintf("pages 请严格输出 %d 页连续推进且【每页完全自包含、无上下文也能独立生图】的漫画/故事分镜。【严禁出封面主题图】：不要在第 1 页画封面图、海报式大标题图或目录简介页，第 1 页直接进入故事第 1 幕真实剧情画面与动作，从第 1 页一路连续讲到最后 1 页！copy 写该页简短台词或剧情字幕；不要写「封面：」前缀；layout 仅从纯漫画/故事分镜图型 SB-006/SC-025/SB-003/SB-007/SC-005/SB-002/SC-007/SC-024 中按节奏轮换，严禁使用 SC-001 封面卡或 IG-* 干货信息图。", req.PageCount)
		} else {
			modeHint = fmt.Sprintf("pages 请严格输出 %d 页连续推进且【每页完全自包含、无上下文也能独立生图】的图文分镜（copy 写精炼画面文案；不要写「封面：」前缀；layout 从 SC-001/IG-007/SC-010/IG-003/SC-020/SC-007/IG-008/SC-025/SC-024/SC-005 中按每页定位挑选，勿全部重复同一编号）。", req.PageCount)
		}
	}
	charHint := "characters 必须为空数组 []。"
	if req.CharacterCount > 0 {
		charHint = fmt.Sprintf("characters 必须严格输出 %d 条独立角色（一角一条，绝不能把 2 个角色写在同一条里），每条含简短 name 与 30~60 字可直接生图的单人外貌穿搭 appearance。", req.CharacterCount)
	}
	selfContainedRule := ""
	if req.PresetID != "xhs_batch" {
		selfContainedRule = `
5. 【单张自包含铁律 — 极其重要】：生图模型每次只看当前这 1 条 topic，完全不知道上一页和下一页画了什么！
   - 严禁使用无上下文的裸代词或抽象概括（如「她」「他」「两人」「他们」「主角」「对方」「同上」「继续」「终于回应」「约定」「恍然大悟」）。
   - 每条 topic（40~90字）必须写齐 4 个可被直接画出来的要素：①具体是谁（用 characters 里的明确角色名 + 简短外貌穿搭特征）；②具体时间与地点；③可见的动作、互动与神态（把心理活动转成画面动作）；④关键故事物件。（仍无需写镜头视角或留白放标题等排版指令，交由画风和图型发挥。）
   - 反面教材：「她终于回应，两人约定明天继续加班」（缺少人物身份、外貌、场景、可见动作，无法正确生图）。
   - 正确示范：「深夜的现代开放式办公室，窗外是微亮的城市夜景。短发穿奶油白针织开衫的林晚坐在亮着屏幕的笔记本电脑前，抬起头带着腼腆微笑看向对面轻轻点头；戴细框眼镜穿驼色卫衣的顾沉站在工位旁，手里递过一杯热咖啡，眼睛亮起笑着回应，桌上散落着文件与便利贴。」`
	}
	sourceSection := ""
	if sc := strings.TrimSpace(req.SourceContent); sc != "" {
		sourceSection = "\n6. 【原文参考材料（必须基于以下文章真实观点、结构、金句与案例提炼拆页，禁止脱离原文胡编）】：\n" + sc
	}
	return fmt.Sprintf(`你只需为已锁定的画布模板填充纯内容，严格只输出一个 JSON 对象（不要输出 nodes、edges 或坐标）：
{
  "title": "6~16字精炼标题",
  "characters": [{"name":"角色名","appearance":"30~60字单人五官发型与标志穿搭"}],
  "pages": [{"topic":"40~90字完全自包含的场景叙事（写清谁+在哪+何时+可见动作神态+关键物件）","copy":"精炼文案","layout":"SC-001"}],
  "persona": {"name":"","niche":"","audience":"","tone":"","pillars":"","taboos":""},
  "copyRequirement": "一句话说明配文语气与互动方向"
}
规则：
1. 主题：「%s」（预置类型：%s，画幅：%s，平台：%s）。
2. %s
3. %s
4. 若预置不是 xhs_batch，persona 省略或留空。%s%s`, req.Topic, req.PresetID, req.Ratio, req.Platform, charHint, modeHint, selfContainedRule, sourceSection)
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
	if isImageFissionPrompt(userPrompt) && !isWallpaperSuitePrompt(userPrompt) {
		topic := extractCleanTitle(userPrompt, 28)
		if topic == "" {
			topic = strings.TrimSpace(userPrompt)
		}
		includeCopy := strings.Contains(userPrompt, "小红书") || strings.Contains(userPrompt, "文案") || strings.Contains(userPrompt, "笔记")
		return &canvasIntentRoute{
			PresetID:       "image_fission",
			Topic:          topic,
			CharacterCount: 0,
			PageCount:      4,
			PortraitView:   "three_view",
			Ratio:          "16:9",
			IncludeCopy:    includeCopy,
			Platform:       "xiaohongshu",
			StyleCount:     1,
		}, true
	}

	// Deterministic fast-path for 5-device wallpaper suite requests (#996/#997) so weak/offline
	// models always route cleanly to the 6-node same-image wallpaper_suite blueprint.
	if isWallpaperSuitePrompt(userPrompt) {
		topic := extractCleanTitle(userPrompt, 24)
		if topic == "" {
			topic = strings.TrimSpace(userPrompt)
		}
		includeCopy := strings.Contains(userPrompt, "小红书") || strings.Contains(userPrompt, "文案") || strings.Contains(userPrompt, "笔记")
		return &canvasIntentRoute{
			PresetID:       "wallpaper_suite",
			Topic:          topic,
			CharacterCount: 0,
			PageCount:      1,
			PortraitView:   "three_view",
			Ratio:          "16:9",
			IncludeCopy:    includeCopy,
			Platform:       "xiaohongshu",
			StyleCount:     1,
		}, true
	}

	sys := `你是画布工作流意图路由器。根据用户输入，严格只输出一个 JSON 对象：
{
  "presetId": "single_poster | single_post | role_series | sticker_pack | style_matrix | ecommerce_batch | wallpaper_suite | image_fission | xhs_batch | novel_promo | custom",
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
- ecommerce_batch：批量做电商图/商品主图/详情页卖点图/套图（固定产品参考图 + 按顺序 EC-* 电商图型，characterCount=0，ratio 默认 "3:4" 或 "1:1"）。
- wallpaper_suite：多设备壁纸五件套/全套壁纸/同一张壁纸适配 PC+笔记本+平板+手机+手表五端尺寸打包（characterCount=0，pageCount=1，ratio="16:9"）。
- image_fission：图片裂变/单图裂变多张同主题不同画面/按四季、视角、场景或自定义方向裂变出多张衍生图（characterCount=0，pageCount 4~8，ratio 默认 "16:9"）。
- xhs_batch：批量做多篇/运营账号矩阵。
- novel_promo：小说推文/漫剧/动态漫视频。
- custom：需要复杂自定义多分支、特殊 combine 融合或包含自定义 AI 处理节点时。`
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
		case "single_poster", "wallpaper_suite", "image_fission":
			route.Ratio = "16:9"
		case "sticker_pack":
			route.Ratio = "1:1"
		default:
			route.Ratio = "3:4"
		}
	}
	if route.PresetID == "wallpaper_suite" {
		route.CharacterCount = 0
		route.PageCount = 1
	} else if route.PresetID == "image_fission" {
		route.CharacterCount = 0
		if route.PageCount < 2 || route.PageCount > 12 {
			route.PageCount = 4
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
