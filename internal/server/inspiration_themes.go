package server

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
)

type inspirationThemeItem struct {
	Tag  string `json:"tag"`
	Text string `json:"text"`
}

type inspirationThemesRequest struct {
	Style      string   `json:"style"`
	StyleName  string   `json:"styleName"`
	Layout     string   `json:"layout"`
	LayoutName string   `json:"layoutName"`
	Color      string   `json:"color"`
	ColorName  string   `json:"colorName"`
	Tone       string   `json:"tone"`
	ToneName   string   `json:"toneName"`
	Exclude    []string `json:"exclude"`
	ModelRef   string   `json:"modelRef"`
}

var inspirationSeedDomains = []string{
	"市井美食与茶饮", "二十四节气与民俗", "城市漫步与老街角落", "居家植物与阳台角落",
	"萌宠日常趣味瞬间", "独立书店与阅读时光", "非遗手作与工坊体验", "短途旅行与车窗风景",
	"咖啡烘焙与面包房", "科学百科与图解科普", "职场治愈与下班生活", "户外露营与自然探索",
	"复古器物与怀旧记忆", "环保生活与旧物改造", "音乐演出与小型展览", "四季衣物与生活收纳",
	"夜间城市烟火气", "茶席花艺与慢生活", "运动健身与活力打卡", "奇思妙想拟人故事",
}

var inspirationFallbackPools = map[string][]string{
	"单图": {
		"清晨阳光洒进窗台的手冲咖啡桌，温暖治愈的手绘风插画",
		"雨后深夜仍在亮灯的街角旧书店，暖黄橱窗与撑伞行人",
		"秋日午后阳台上晒太阳的橘猫与藤编躺椅，微风拂动绿植",
		"雪夜热气腾腾的街边关东煮小摊，暖黄灯笼与归途旅人",
		"藏在森林木屋里的手工作坊，木桌工具、干花与阳光光斑",
		"摆满新鲜无花果和法棍的复古面包房长桌，手写黑板价目表",
		"傍晚归港的小木船与晚霞湖面，芦苇摇曳、炊烟袅袅",
		"午后图书馆靠窗长桌，摊开的素描本、铅笔盒与橘子汽水",
	},
	"多图": {
		"画 4 张周末去菜市场买菜做饭的治愈日常手账，温暖生活气息",
		"画 4 张打工人下班后的夜间充电仪式：散步、泡茶、读书、入眠",
		"画 4 张四季茶饮风物图鉴：春樱气泡、夏瓜冰酿、秋桂拿铁、冬姜热饮",
		"画 4 张新手居家绿植养护指南：挑盆配土、见干见湿、修剪换盆、温暖过冬",
		"画 4 张猫咪的一天治愈日记：晨间伸懒腰、窗台盯飞鸟、午睡毛线团、夜间跑酷",
		"画 4 张轻装短途旅行收纳清单：穿搭折衣、洗漱分装、随身相机包、火车票手账",
	},
	"海报": {
		"做一张春日手作市集竖版海报，暖纸手绘插画质感",
		"做一张独立咖啡馆「初夏冷萃节」竖版手绘风活动海报",
		"做一张社区周末旧书交换与二手好物市集竖版宣传海报",
		"做一张秋日森林音乐露营节手绘插画风竖版主题海报",
		"做一张美术馆「日常里的诗意」插画个展宣传竖版海报",
		"做一张非遗陶艺体验工坊「捏一只自己的杯子」手绘风海报",
	},
}

func pickThreeDistinctSeeds() (string, string, string) {
	perm := rand.Perm(len(inspirationSeedDomains))
	return inspirationSeedDomains[perm[0]], inspirationSeedDomains[perm[1]], inspirationSeedDomains[perm[2]]
}

func normalizeThemeTag(raw string, idx int) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.Contains(s, "单") || s == "single":
		return "单图"
	case strings.Contains(s, "多") || strings.Contains(s, "组") || strings.Contains(s, "套") || s == "multi" || s == "series":
		return "多图"
	case strings.Contains(s, "海") || s == "poster":
		return "海报"
	}
	order := []string{"单图", "多图", "海报"}
	if idx >= 0 && idx < len(order) {
		return order[idx]
	}
	return "单图"
}

func fallbackInspirationThemes(exclude []string) []inspirationThemeItem {
	exSet := map[string]bool{}
	for _, x := range exclude {
		if t := strings.TrimSpace(x); t != "" {
			exSet[t] = true
		}
	}
	tags := []string{"单图", "多图", "海报"}
	out := make([]inspirationThemeItem, 0, 3)
	for _, tag := range tags {
		pool := inspirationFallbackPools[tag]
		var cands []string
		for _, item := range pool {
			if !exSet[item] {
				cands = append(cands, item)
			}
		}
		if len(cands) == 0 {
			cands = pool
		}
		pick := cands[rand.Intn(len(cands))]
		exSet[pick] = true
		out = append(out, inspirationThemeItem{Tag: tag, Text: pick})
	}
	return out
}

func parseAIInspirationThemes(raw string, exclude []string) ([]inspirationThemeItem, bool) {
	clean := strings.TrimSpace(extractJSON(raw))
	if clean == "" {
		return nil, false
	}
	var rawList []struct {
		Tag  string `json:"tag"`
		Text string `json:"text"`
	}
	var obj struct {
		Themes []struct {
			Tag  string `json:"tag"`
			Text string `json:"text"`
		} `json:"themes"`
		Items []struct {
			Tag  string `json:"tag"`
			Text string `json:"text"`
		} `json:"items"`
	}
	if strings.HasPrefix(clean, "[") {
		if json.Unmarshal([]byte(clean), &rawList) != nil {
			return nil, false
		}
	} else {
		if json.Unmarshal([]byte(clean), &obj) != nil {
			return nil, false
		}
		rawList = obj.Themes
		if len(rawList) == 0 {
			rawList = obj.Items
		}
	}
	if len(rawList) == 0 {
		return nil, false
	}

	exSet := map[string]bool{}
	for _, x := range exclude {
		if t := strings.TrimSpace(x); t != "" {
			exSet[t] = true
		}
	}

	byTag := map[string]string{}
	seenText := map[string]bool{}
	for i, it := range rawList {
		txt := strings.TrimSpace(it.Text)
		if txt == "" || exSet[txt] || seenText[txt] {
			continue
		}
		tag := normalizeThemeTag(it.Tag, i)
		if byTag[tag] != "" {
			continue
		}
		byTag[tag] = txt
		seenText[txt] = true
	}

	tags := []string{"单图", "多图", "海报"}
	if len(byTag) == 3 {
		out := make([]inspirationThemeItem, 0, 3)
		for _, tag := range tags {
			out = append(out, inspirationThemeItem{Tag: tag, Text: byTag[tag]})
		}
		return out, true
	}

	if len(byTag) == 0 {
		return nil, false
	}

	fb := fallbackInspirationThemes(exclude)
	out := make([]inspirationThemeItem, 0, 3)
	for i, tag := range tags {
		if txt := byTag[tag]; txt != "" {
			out = append(out, inspirationThemeItem{Tag: tag, Text: txt})
		} else {
			out = append(out, fb[i])
		}
	}
	return out, true
}

func buildInspirationThemesPrompt(req inspirationThemesRequest) (string, string) {
	dSingle, dMulti, dPoster := pickThreeDistinctSeeds()
	var hints []string
	if v := firstStr(req.StyleName, req.Style); v != "" {
		hints = append(hints, "参考氛围/画风倾向："+v)
	}
	if v := firstStr(req.ColorName, req.Color); v != "" {
		hints = append(hints, "配色感觉："+v)
	}
	if v := firstStr(req.ToneName, req.Tone); v != "" {
		hints = append(hints, "色调情绪："+v)
	}
	var exclLines []string
	for _, ex := range req.Exclude {
		if t := strings.TrimSpace(ex); t != "" {
			exclLines = append(exclLines, "- "+t)
		}
	}

	sys := `你是手绘风创作工作台的「灵感选题策划师」。
请严格输出一个 JSON 对象，不要输出 Markdown 代码块或任何解释：
{
  "themes": [
    {"tag": "单图", "text": "..."},
    {"tag": "多图", "text": "..."},
    {"tag": "海报", "text": "..."}
  ]
}
生成规范：
1. 必须按顺序给出正好 3 条、彼此题材完全不同的中文创作主题：
   - 第 1 条 tag 必须是 "单图"：写一个具体生动、有生活质感或故事感的单张画面主题（15~32字），语言自然像创作者日常想法，禁止出现 FA-001/SC-008 等编号或“8k、渲染、镜头参数”等机器术语。
   - 第 2 条 tag 必须是 "多图"：必须以「画 4 张……」或「画 6 张……」开头（18~38字），描述一套适合图文笔记/组图展示的步骤图鉴、日常分镜、清单或对比系列。
   - 第 3 条 tag 必须是 "海报"：必须以「做一张……」开头（15~34字），写一个具体的市集、展览、快闪活动、读书会、工作坊或节气主题海报需求。
2. 三条都要脑洞新鲜、接地气且画面可想象，避免千篇一律的“阳光咖啡桌 / 春日市集 / 菜市场手账”。`

	var user strings.Builder
	user.WriteString(fmt.Sprintf("本次随机灵感方向种子（请紧扣这三个不同领域自由发挥，种子号 %d）：\n", time.Now().UnixNano()%100000))
	user.WriteString("- 单图方向：" + dSingle + "\n")
	user.WriteString("- 多图方向：" + dMulti + "\n")
	user.WriteString("- 海报方向：" + dPoster + "\n")
	if len(hints) > 0 {
		user.WriteString("\n" + strings.Join(hints, "；") + "（仅作氛围参考，不要写进编号）\n")
	}
	if len(exclLines) > 0 {
		user.WriteString("\n以下主题刚刚展示过，严禁重复或相似表达：\n" + strings.Join(exclLines, "\n") + "\n")
	}
	return sys, user.String()
}

func (s *Server) createInspirationThemes(w http.ResponseWriter, r *http.Request) (any, error) {
	var body inspirationThemesRequest
	_ = decode(r, &body)

	sys, user := buildInspirationThemesPrompt(body)
	msgs := []providers.ChatMessage{
		{Role: "system", Content: sys},
		{Role: "user", Content: user},
	}

	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()

	route, err := resolveAIRouteForScene("text", "studioPlan", body.ModelRef)
	if err != nil {
		return map[string]any{
			"ok":      true,
			"source":  "local",
			"themes":  fallbackInspirationThemes(body.Exclude),
			"warning": err.Error(),
		}, nil
	}

	callHarness := func() ([]inspirationThemeItem, string, error) {
		res, hErr := s.callHarnessText(ctx, route, msgs, true)
		if hErr != nil {
			return nil, "", hErr
		}
		items, ok := parseAIInspirationThemes(res.Text, body.Exclude)
		if !ok {
			return nil, "", fmt.Errorf("本地 Harness 返回主题格式无法解析")
		}
		return items, "harness", nil
	}
	callSite := func() ([]inspirationThemeItem, string, error) {
		if s.Site == nil || !s.Site.LoggedIn() {
			return nil, "", fmt.Errorf("未登录手绘风账号")
		}
		temp := 1.0
		res, sErr := s.Site.AIChat(ctx, site.AIChatRequest{
			Capability:   "text",
			Model:        route.Model,
			Messages:     msgs,
			JSONMode:     true,
			Temperature:  &temp,
			MaxTokens:    512,
			FeatureScope: "client_chat",
		})
		if sErr != nil {
			return nil, "", sErr
		}
		items, ok := parseAIInspirationThemes(firstStr(res.Content, res.Text), body.Exclude)
		if !ok {
			return nil, "", fmt.Errorf("网站文字服务返回主题格式无法解析")
		}
		return items, "site", nil
	}
	callProvider := func(tp settings.Provider, model string) ([]inspirationThemeItem, string, error) {
		reply, pErr := providers.Chat(ctx, tp, model, msgs, true)
		if pErr != nil {
			return nil, "", pErr
		}
		items, ok := parseAIInspirationThemes(reply, body.Exclude)
		if !ok {
			return nil, "", fmt.Errorf("自定义文字模型返回主题格式无法解析")
		}
		return items, "provider", nil
	}

	var themes []inspirationThemeItem
	var source string
	var aiErr error

	switch route.Mode {
	case "harness":
		themes, source, aiErr = callHarness()
	case "provider":
		themes, source, aiErr = callProvider(route.Provider, route.Model)
	case "site":
		themes, source, aiErr = callSite()
	default:
		if s.Site != nil && s.Site.LoggedIn() {
			themes, source, aiErr = callSite()
		}
		if len(themes) == 0 {
			if tp, model, ok := findTextProviderFor("text"); ok {
				themes, source, aiErr = callProvider(tp, model)
			}
		}
	}

	if len(themes) == 3 {
		resp := map[string]any{
			"ok":     true,
			"source": source,
			"themes": themes,
		}
		if route.Mode == "harness" {
			resp["harness"] = route.Harness.ID
		}
		return resp, nil
	}

	resp := map[string]any{
		"ok":     true,
		"source": "local",
		"themes": fallbackInspirationThemes(body.Exclude),
	}
	if aiErr != nil {
		resp["warning"] = aiErr.Error()
	}
	return resp, nil
}
