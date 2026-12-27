package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/yang0/handraw-client/internal/harnesses"
	"github.com/yang0/handraw-client/internal/prompt"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
)

type chatPlanTurn struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatPlanSelected struct {
	Style1        string   `json:"style1"`
	Style2        string   `json:"style2"`
	Layout        string   `json:"layout"`
	Colors        []string `json:"colors"`
	Color         string   `json:"color"`
	SkipColor     bool     `json:"skipColor,omitempty"`
	ColorEnabled  *bool    `json:"colorEnabled,omitempty"`
	Tones         []string `json:"tones"`
	Tone          string   `json:"tone"`
	Moods         []string `json:"moods"`
	Mood          string   `json:"mood"`
	Mode          string   `json:"mode"`
	Ratio         string   `json:"ratio"`
	Whitespace    string   `json:"whitespace"`
	Audience      string   `json:"audience"`
	BusinessScene string   `json:"businessScene"`
}

func (sel chatPlanSelected) skipColor() bool {
	return sel.SkipColor || (sel.ColorEnabled != nil && !*sel.ColorEnabled)
}

type chatPlanRequest struct {
	Message       string           `json:"message"`
	History       []chatPlanTurn   `json:"history"`
	Selected      chatPlanSelected `json:"selected"`
	ModelRef      string           `json:"modelRef"`
	RefPaths      []string         `json:"refPaths,omitempty"`
	TargetCount   int              `json:"targetCount,omitempty"`
	DesignRequest bool             `json:"designRequest,omitempty"`
}

type chatPlanCommon struct {
	Style1        string   `json:"style1"`
	Style1Name    string   `json:"style1Name"`
	Style2        string   `json:"style2"`
	Style2Name    string   `json:"style2Name"`
	Mode          string   `json:"mode"`
	ModeOverride  bool     `json:"modeOverride,omitempty"`
	Ratio         string   `json:"ratio"`
	Colors        []string `json:"colors"`
	ColorNames    []string `json:"colorNames"`
	Tones         []string `json:"tones"`
	Moods         []string `json:"moods"`
	Whitespace    string   `json:"whitespace"`
	Audience      string   `json:"audience"`
	BusinessScene string   `json:"businessScene"`
}

type chatPlanItem struct {
	Index       int    `json:"index"`
	Role        string `json:"role,omitempty"` // cover | body | summary (#389)
	Title       string `json:"title"`
	Subject     string `json:"subject"`
	DisplayCopy string `json:"displayCopy"`
	Layout      string `json:"layout"`
	LayoutName  string `json:"layoutName"`
	Ratio       string `json:"ratio"`
	Mood        string `json:"mood"`
}

type chatPlanResponse struct {
	OK            bool           `json:"ok"`
	Source        string         `json:"source"`
	Intent        string         `json:"intent,omitempty"`
	DesignRequest bool           `json:"designRequest"`
	StyleLocked   bool           `json:"styleLocked"`
	Kind          string         `json:"kind"` // single | multi
	Reply         string         `json:"reply"`
	Common        chatPlanCommon `json:"common"`
	Items         []chatPlanItem `json:"items"`
}

func resolvePlanIntent(rawIntent string, itemCount int, explicitDesign bool) (string, bool) {
	in := strings.ToLower(strings.TrimSpace(rawIntent))
	isMulti := itemCount > 1
	if explicitDesign || isMulti {
		if in == "" || in == "preserve_input" || in == "preserve" || in == "verbatim" {
			if isMulti {
				return "multi", true
			}
			return "design", true
		}
		return in, true
	}
	switch in {
	case "preserve_input", "preserve", "verbatim":
		return "preserve_input", false
	case "design", "edit", "edit_previous", "multi", "multi_items", "refine", "refine_theme":
		return in, true
	case "":
		return "design", true
	default:
		return in, true
	}
}

func (s *Server) studioChatPlan(w http.ResponseWriter, r *http.Request) (any, error) {
	p, err := s.pack()
	if err != nil {
		return nil, err
	}
	var body chatPlanRequest
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	body.Message = trimOuterBlankLines(body.Message)
	if body.Message == "" {
		return nil, bad("请先输入想画的内容或修改意见")
	}
	if body.TargetCount == 1 || body.TargetCount < 0 {
		body.TargetCount = 0
	} else if body.TargetCount > 18 {
		body.TargetCount = 18
	}
	if body.TargetCount >= 2 {
		body.DesignRequest = true
	}
	body.Selected = normalizeChatSelected(body.Selected)
	snap := s.communityCatalog(r.Context(), false)
	refDataURLs, refLocalPaths := encodePlanRefThumbnails(body.RefPaths)

	route, err := resolveAIRouteForScene("text", "studioPlan", body.ModelRef)
	if err != nil {
		return nil, err
	}

	planWithSite := func() (*chatPlanResponse, error) {
		if len(refDataURLs) > 0 {
			msgs := buildChatPlanMessagesWithRefs(p, snap, body, refDataURLs)
			aiRes, vErr := s.Site.AIChat(r.Context(), site.AIChatRequest{
				Capability:   "vision",
				Model:        route.Model,
				Messages:     msgs,
				JSONMode:     true,
				FeatureScope: "studio_plan",
			})
			if vErr == nil && strings.TrimSpace(aiRes.Content) != "" {
				raw := json.RawMessage(extractJSON(aiRes.Content))
				if resp, pErr := parseAndNormalizeChatPlan(raw, p, body.Selected, "site"); pErr == nil {
					return resp, nil
				}
			} else if limit, ok := parseVisionImageLimitError(vErr); ok && len(refDataURLs) > 1 {
				if digests, dErr := s.digestVisionImagesInBatches(r.Context(), "site:vision", refDataURLs, refLocalPaths, limit, "studio_plan"); dErr == nil && len(digests) > 0 {
					body.Message = body.Message + "\n\n【参考图分批识图摘要】\n" + strings.Join(digests, "\n\n")
					refDataURLs = nil
					refLocalPaths = nil
				}
			}
		}
		if route.Model != "" {
			msgs := buildChatPlanMessages(p, snap, body)
			aiRes, cErr := s.Site.AIChat(r.Context(), site.AIChatRequest{
				Capability:   "text",
				Model:        route.Model,
				Messages:     msgs,
				JSONMode:     true,
				FeatureScope: "studio_plan",
			})
			if cErr != nil {
				return nil, cErr
			}
			raw := json.RawMessage(extractJSON(firstStr(aiRes.Content, aiRes.Text)))
			resp, pErr := parseAndNormalizeChatPlan(raw, p, body.Selected, "site")
			if pErr != nil {
				return nil, bad("官方智能文字服务返回的主题规划无法解析")
			}
			return resp, nil
		}
		hist := make([]map[string]string, 0, len(body.History))
		start := 0
		if len(body.History) > 8 {
			start = len(body.History) - 8
		}
		for _, h := range body.History[start:] {
			role := strings.TrimSpace(h.Role)
			content := strings.TrimSpace(h.Content)
			if content == "" || (role != "user" && role != "assistant") {
				continue
			}
			hist = append(hist, map[string]string{"role": role, "content": content})
		}
		selectedPayload := map[string]any{
			"style1":        body.Selected.Style1,
			"style2":        body.Selected.Style2,
			"layout":        body.Selected.Layout,
			"colors":        body.Selected.Colors,
			"tones":         body.Selected.Tones,
			"moods":         body.Selected.Moods,
			"mode":          body.Selected.Mode,
			"ratio":         body.Selected.Ratio,
			"whitespace":    body.Selected.Whitespace,
			"audience":      body.Selected.Audience,
			"businessScene": body.Selected.BusinessScene,
		}
		if body.Selected.skipColor() {
			selectedPayload["colors"] = []string{}
			selectedPayload["skipColor"] = true
			selectedPayload["colorEnabled"] = false
		}
		siteMsg := body.Message
		if body.TargetCount >= 2 {
			siteMsg = fmt.Sprintf("请将以下小红书选题拆分为 %d 张连贯图文分镜大纲（封面+干货内页+总结收藏卡，每页配简短清晰的画面大字）：%s", body.TargetCount, body.Message)
		}
		req := map[string]any{
			"message":  siteMsg,
			"history":  hist,
			"selected": selectedPayload,
		}
		if body.DesignRequest {
			req["designRequest"] = true
		}
		raw, err := s.Site.ChatPlan(r.Context(), req)
		if err != nil {
			return nil, err
		}
		resp, err := parseAndNormalizeChatPlan(raw, p, body.Selected, "site")
		if err != nil {
			return nil, err
		}
		return resp, nil
	}

	planWithSiteBatch := func(count int) (*chatPlanResponse, error) {
		req := map[string]any{
			"seed":       body.Message,
			"count":      count,
			"layoutMode": "ai",
			"styleId":    body.Selected.Style1,
		}
		if body.Selected.Layout != "" {
			req["layoutMode"] = "fixed"
			req["fixedLayout"] = body.Selected.Layout
		}
		raw, err := s.Site.BatchPlan(r.Context(), req)
		if err != nil {
			return nil, err
		}
		cards := seriesCards(raw)
		if len(cards) == 0 {
			return nil, bad("线上规划返回为空")
		}
		items := make([]chatPlanItem, 0, len(cards))
		for i, c := range cards {
			if i >= 18 {
				break
			}
			items = append(items, chatPlanItem{
				Index:       i + 1,
				Title:       firstStr(c["title"], fmt.Sprintf("第 %d 张", i+1)),
				Subject:     c["theme"],
				DisplayCopy: c["text"],
				Layout:      firstStr(c["layout"], body.Selected.Layout),
				Ratio:       body.Selected.Ratio,
			})
		}
		resp := &chatPlanResponse{
			OK:            true,
			Source:        "site",
			Intent:        "multi",
			DesignRequest: true,
			Reply:         fmt.Sprintf("已规划 %d 张系列主题方案，你可以直接生成或微调单张内容。", len(items)),
			Items:         items,
		}
		finalizeChatPlan(resp, p, body.Selected, body.Message)
		return resp, nil
	}

	planWithProvider := func(tp settings.Provider, model string) (*chatPlanResponse, error) {
		if len(refDataURLs) > 0 && providerModelSupportsVision(tp, model) {
			vMsgs := buildChatPlanMessagesWithRefs(p, snap, body, refDataURLs)
			if vReply, vErr := providers.Chat(r.Context(), tp, model, vMsgs, true); vErr == nil {
				vRaw := json.RawMessage(extractJSON(vReply))
				if vResp, pErr := parseAndNormalizeChatPlan(vRaw, p, body.Selected, "provider"); pErr == nil {
					return vResp, nil
				}
			} else if limit, ok := parseVisionImageLimitError(vErr); ok && len(refDataURLs) > 1 {
				if digests, dErr := s.digestVisionImagesInBatches(r.Context(), body.ModelRef, refDataURLs, refLocalPaths, limit, "studio_plan"); dErr == nil && len(digests) > 0 {
					body.Message = body.Message + "\n\n【参考图分批识图摘要】\n" + strings.Join(digests, "\n\n")
					refDataURLs = nil
					refLocalPaths = nil
				}
			}
		}
		msgs := buildChatPlanMessages(p, snap, body)
		reply, err := providers.Chat(r.Context(), tp, model, msgs, true)
		if err != nil {
			return nil, err
		}
		raw := json.RawMessage(extractJSON(reply))
		resp, err := parseAndNormalizeChatPlan(raw, p, body.Selected, "provider")
		if err != nil {
			return nil, bad("自定义文本模型返回的主题规划无法解析")
		}
		return resp, nil
	}

	planWithHarness := func() (*chatPlanResponse, error) {
		msgs := buildChatPlanMessages(p, snap, body)
		if len(refLocalPaths) > 0 {
			hMsgs := make([]harnesses.Message, 0, len(msgs))
			for _, m := range msgs {
				txt, _ := m.Content.(string)
				hMsgs = append(hMsgs, harnesses.Message{Role: m.Role, Content: txt})
			}
			if len(hMsgs) > 0 {
				prev, _ := hMsgs[len(hMsgs)-1].Content.(string)
				hMsgs[len(hMsgs)-1].Content = prev + "\n\n【用户挂载了参考实拍图】请结合所附参考图中的产品/人物/场景特征规划分页主题，使大纲贴合实物细节。"
			}
			if hRes, hErr := harnesses.Chat(r.Context(), route.Harness, harnesses.ChatRequest{
				Messages: hMsgs,
				Images:   refLocalPaths,
				JSONMode: true,
				Model:    route.HarnessSubModel,
			}); hErr == nil {
				hRaw := json.RawMessage(extractJSON(hRes.Text))
				if hResp, pErr := parseAndNormalizeChatPlan(hRaw, p, body.Selected, "harness"); pErr == nil {
					return hResp, nil
				}
			}
		}
		res, err := s.callHarnessText(r.Context(), route, msgs, true)
		if err != nil {
			return nil, err
		}
		raw := json.RawMessage(extractJSON(res.Text))
		resp, err := parseAndNormalizeChatPlan(raw, p, body.Selected, "harness")
		if err != nil {
			return nil, bad("本地 Harness 返回的主题规划无法解析")
		}
		return resp, nil
	}

	applyOverrides := func(res *chatPlanResponse, err error) (*chatPlanResponse, error) {
		if err != nil || res == nil {
			return res, err
		}
		intent, designReq := resolvePlanIntent(res.Intent, len(res.Items), body.DesignRequest)
		res.Intent = intent
		res.DesignRequest = designReq
		// Lossless backfill (#243, handraw-web#643/#644): when AI classifies a
		// single-image turn as preserve_input, copy the user's exact input into
		// items[0].subject so no word is lost. Never truncate multi-item AI plans.
		if !designReq && intent == "preserve_input" && len(res.Items) == 1 {
			first := res.Items[0]
			first.Index = 1
			first.Subject = body.Message
			first.DisplayCopy = ""
			if strings.TrimSpace(first.Title) == "" {
				first.Title = firstStr(firstNRunes(body.Message, 14), "主题创作")
			}
			res.Items = []chatPlanItem{first}
			res.Kind = "single"
		} else if hasIntentionalHorizontalSpacing(body.Message) {
			for i := range res.Items {
				res.Items[i].Subject = restoreSourceLineWhitespace(body.Message, res.Items[i].Subject)
				if res.Items[i].DisplayCopy != "" {
					res.Items[i].DisplayCopy = restoreSourceLineWhitespace(body.Message, res.Items[i].DisplayCopy)
				}
			}
		}
		finalizeChatPlanWithOverrides(res, p, snap, body.Selected, body.Message)
		if body.TargetCount >= 2 {
			ensureXHSSuiteRecipeDefaults(res, p, body.Selected, body.Message)
		}
		return res, nil
	}

	switch route.Mode {
	case "harness":
		return applyOverrides(planWithHarness())
	case "provider":
		return applyOverrides(planWithProvider(route.Provider, route.Model))
	case "site":
		if !s.Site.LoggedIn() {
			return nil, site.ErrNotLoggedIn
		}
		return applyOverrides(planWithSite())
	default:
		if s.Site.LoggedIn() {
			if res, err := planWithSite(); err == nil {
				return applyOverrides(res, nil)
			}
		}
		if tp, model, ok := findTextProviderFor("text"); ok {
			if res, err := planWithProvider(tp, model); err == nil {
				return applyOverrides(res, nil)
			}
		}
		if s.Site.LoggedIn() {
			cnt, lines := detectMultiIntent(body.Message)
			if body.TargetCount >= 2 {
				cnt = body.TargetCount
			}
			if cnt >= 2 && len(lines) == 0 {
				if res, err := planWithSiteBatch(cnt); err == nil {
					return applyOverrides(res, nil)
				}
			}
		}
		return applyOverrides(buildLocalChatPlanWithCount(p, body.Message, body.Selected, body.TargetCount), nil)
	}
}

func normalizeChatSelected(sel chatPlanSelected) chatPlanSelected {
	sel.Style1 = strings.TrimSpace(sel.Style1)
	sel.Style2 = strings.TrimSpace(sel.Style2)
	sel.Layout = strings.TrimSpace(sel.Layout)
	if prompt.IsLogoLayoutID(sel.Layout) {
		sel.Mode = "pure-image"
	} else if strings.TrimSpace(sel.Mode) != "" {
		sel.Mode = normalizeChatMode(sel.Mode)
	}
	sel.Ratio = strings.TrimSpace(sel.Ratio)
	sel.Whitespace = strings.TrimSpace(sel.Whitespace)
	sel.Audience = strings.TrimSpace(sel.Audience)
	sel.BusinessScene = strings.TrimSpace(sel.BusinessScene)

	if sel.skipColor() {
		sel.SkipColor = true
		sel.Color = ""
		sel.Colors = []string{}
	} else if len(sel.Colors) == 0 && strings.TrimSpace(sel.Color) != "" {
		for _, tok := range strings.FieldsFunc(sel.Color, func(r rune) bool { return r == ',' || r == '+' || r == '，' }) {
			if t := strings.TrimSpace(tok); t != "" {
				sel.Colors = append(sel.Colors, t)
			}
		}
	}
	if len(sel.Tones) == 0 && strings.TrimSpace(sel.Tone) != "" {
		sel.Tones = []string{strings.TrimSpace(sel.Tone)}
	}
	if len(sel.Moods) == 0 && strings.TrimSpace(sel.Mood) != "" {
		for _, tok := range strings.FieldsFunc(sel.Mood, func(r rune) bool { return r == ',' || r == '，' || r == '、' }) {
			if t := strings.TrimSpace(tok); t != "" {
				sel.Moods = append(sel.Moods, t)
			}
		}
	}
	return sel
}

func normalizeChatMode(m string) string {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case "pure", "pure-image", "pure_image":
		return "pure-image"
	case "poster":
		return "poster"
	case "graphic-text", "graphic_text", "text", "":
		return "graphic-text"
	default:
		return "graphic-text"
	}
}

var reValidRatio = regexp.MustCompile(`^\d+(?:\.\d+)?:\d+(?:\.\d+)?$`)
var reStrayCopyLine = regexp.MustCompile(`(?m)(?:^|\n)\s*画面文字[：:][^\n]*`)

func normalizeChatRatio(r, fallback string) string {
	r = strings.TrimSpace(r)
	if reValidRatio.MatchString(r) {
		return r
	}
	fallback = strings.TrimSpace(fallback)
	if reValidRatio.MatchString(fallback) {
		return fallback
	}
	return "3:4"
}

func buildChatPlanMessages(p *resources.Pack, snap communityCatalogSnapshot, body chatPlanRequest) []providers.ChatMessage {
	allStyles := mergedCanvasStyles(p, snap)
	byCode := make(map[string]resources.Style, len(allStyles))
	for _, st := range allStyles {
		if k := strings.ToUpper(strings.TrimSpace(st.Number)); k != "" {
			byCode[k] = st
		}
	}
	formatStyleEntry := func(st resources.Style) string {
		name := firstStr(st.NameZh, st.GenerationName, st.Number)
		if st.PromptHidden || st.SiteModelOnly {
			return fmt.Sprintf("%s(%s)", st.Number, name)
		}
		trait := firstNRunes(strings.TrimSpace(firstStr(st.Traits, st.Description)), 20)
		if trait != "" {
			return fmt.Sprintf("%s(%s)-%s", st.Number, name, trait)
		}
		return fmt.Sprintf("%s(%s)", st.Number, name)
	}

	var styleCatalog []string
	added := map[string]bool{}
	addStyle := func(st resources.Style) {
		k := strings.ToUpper(strings.TrimSpace(st.Number))
		if k == "" || added[k] {
			return
		}
		added[k] = true
		styleCatalog = append(styleCatalog, formatStyleEntry(st))
	}

	// Always include user-selected exclusive/community styles with their live name
	// so the planner recognizes them without leaking stale static names (#212).
	for _, selCode := range []string{body.Selected.Style1, body.Selected.Style2} {
		if st, ok := byCode[strings.ToUpper(strings.TrimSpace(selCode))]; ok {
			addStyle(st)
		}
	}

	// Curate a cross-group candidate pool sorted by content affinity first (#295),
	// avoiding the positional bias of feeding only the first 40 FA-* styles (where FA-002 sits #1).
	usablePool := filterUsableChatStyles(allStyles, body.Message)
	for _, rc := range recommendCanvasStylesLocally(body.Message, usablePool, 16) {
		if st, ok := byCode[strings.ToUpper(strings.TrimSpace(rc.ID))]; ok {
			addStyle(st)
		}
	}
	// Round-robin fill across all style groups (FA, FB, FC, FD, FE, ...) up to 48 entries.
	byGroup := map[string][]resources.Style{}
	var groupKeys []string
	for _, st := range usablePool {
		grp := canvasStyleGroupCode(st)
		if _, exists := byGroup[grp]; !exists {
			groupKeys = append(groupKeys, grp)
		}
		byGroup[grp] = append(byGroup[grp], st)
	}
	sort.Strings(groupKeys)
	for round := 0; len(styleCatalog) < 48; round++ {
		progressed := false
		for _, grp := range groupKeys {
			if len(styleCatalog) >= 48 {
				break
			}
			list := byGroup[grp]
			if round < len(list) {
				addStyle(list[round])
				progressed = true
			}
		}
		if !progressed {
			break
		}
	}
	layoutCatalog := curateChatPlanLayouts(p, body.TargetCount >= 2, body.Selected.Layout)
	skipColor := body.Selected.skipColor()
	var colorCatalog []string
	if !skipColor {
		for i, c := range p.Colors {
			if i >= 24 {
				break
			}
			colorCatalog = append(colorCatalog, fmt.Sprintf("%s(%s)", c.ID, c.NameZh))
		}
	}

	multiTurnReminder := ""
	if len(body.History) > 0 {
		multiTurnReminder = "\n【多轮语义判别提醒】当前会话存在历史记录。请结合上下文语境准确区分：（a）只有当用户明显针对上一轮方案提修改（如“把背景换成海边”“第2张字少点”）时才设 intent=\"edit\"；（b）若用户发来一篇待拆分的笔记/多要点内容并要求分段输出图片，设 intent=\"multi\" 与 kind=\"multi\"；（c）若用户发来的是一段全新的独立单图画面、场景或长短提示词（即使文本内含“换”“改”“保留”等字眼，如台词“换位思考”），必须设 intent=\"preserve_input\" 并原样保留用户输入，严禁改写。"
	}
	colorRule := ""
	colorSchemaVal := `["主题色编号"]`
	colorCatalogLine := "\n可选主题色示例：" + strings.Join(colorCatalog, "、")
	if skipColor {
		colorRule = "\n【主题色已关闭】用户已在界面关闭主题色开关：严禁推荐、补齐或填写任何主题色，common.colors 必须始终返回空数组 []，且不要在 items[].subject 中额外强加主题色编号。"
		colorSchemaVal = "[]"
		colorCatalogLine = ""
	}
	sys := fmt.Sprintf(`你是「手绘风」主题策划与配方搭配助手。
核心铁律（必须严格遵守）：
1. 不要在提示词里设计画面！画面设计（构图、镜头视角、光影布局、人物动作姿态、道具摆设、前景中景背景细节、视觉隐喻）完全是生图模型的事情。
2. 由你语义裁决意图 intent（最高原则：尽量原样保留用户输入，除非用户明确提出设计/拆分/修改请求）：
   - 无论用户输入很短（如“云中雀”“猫”）还是很长（如自带分镜、【画面：...】【文字：...】【留白：...】、对白、文案脚本），只要用户没有明确要求你设计、规划、润色、写海报文案、拆分多张或修改上一轮方案，就必须设为 intent="preserve_input"、kind="single"，只从目录补齐未选的画风%s，并原原本本把用户输入放入 items[0].subject，严禁概括、压缩、改写或脑补！
   - 当 intent="preserve_input" 且用户输入里已经自带明确画面/文字/留白要求时，items[0].layout 必须留空 ""，不要强行套用社媒排版图型覆盖用户构图。
   - 只有当用户明确提出设计请求（如要求设计主题、写海报文案、拆多张套图），才设为 intent="design" 或 intent="multi"，且只细化主题要点或拆分主题，不要替生图模型设计镜头光影。
   - 若有历史对话（多轮模式）：基于上下文语义判断用户最新消息是在修改上一轮方案（intent="edit"）还是发出全新的独立主题/画面输入（intent="preserve_input"）。
3. 多图拆分与数量规划（完全由你自主判断，不要硬塞成 1 张）：
   - 只要用户表达了想输出多张图，或粘贴了一篇包含多个要点/段落/案例的笔记、文章、文案并要求分段出图、做配图、拆成多张图或做系列套图，必须设 intent="multi"、kind="multi"。
   - 输出几张（2~18 张）、每张的主题与内容如何拆分，完全由你根据原文逻辑与信息密度自主合理决定（例如封面/痛点引入 + 各核心要点 + 案例或互动收尾；每张的 items[i].subject 应忠实保留该段原文的核心观点、具体数字与金句，严禁把多段长笔记硬压成 1 张图，也严禁编造原文不存在的事实）。
   - **严禁破坏空格与缩进对齐结构**：若原文包含树状图、词根分支图、流程图、表格或依赖行首空格/连续多空格上下对齐的排版文本，拆分到每页 items[i].subject 时必须**逐字逐空格原样保留每一行的行首缩进和行内连续空格**，严禁去掉行首空格或把多个空格压缩成单个空格！
   - 若只是单幅主题或单幅场景描述且无需拆图，设 kind="single"，items 只包含 1 项。
4. 写主题（items[].subject）时绝对不要把画风考虑进去！无论用户锁定或推荐了什么画风（哪怕画风名称带有题材联想，如山海奇兽、赛博朋克、古风等），主题内容都必须 100%% 忠于用户输入，绝不允许为了迎合画风而改写、替换或偏移主题的题材、角色、时代背景或措辞；也不要在 items[].subject 里写入任何画风名称、风格特征或参数标签。若用户在 selected 中已经指定了 style1/style2/mode/ratio/colors/layout，必须尊重用户已选项；**唯一例外**：当用户本次需求中明确要求不要有文字/不要文字/不要字/无文字/不加字/纯图/不要文案/no text 时（排除“不要文字重叠/遮挡/错别字/太小/太多/乱码”等对文字质量的要求），即使 selected.mode 为 "graphic-text"，本次也必须将 common.mode 设为 "pure-image"、items[].displayCopy 留空 ""，非 Logo 场景 items[].layout 留空 ""。未指定画风时必须结合主题题材、受众与氛围从下方跨分组画风目录中挑选最契合的编号，严禁偷懒固定选列表第 1 个或 FA-002。无明确结构化版式需求时 items[].layout 优先留空 ""。
5. 影调（tones）、情绪（moods）、留白（whitespace）、目标受众（audience）、业务场景（businessScene）属于左侧「更多设置」的用户自选项，Skill 严禁代填；若用户已填写则作为参考，未填写时不要输出或编造这些字段。%s%s
6. 只返回严格 JSON，不要包含 Markdown 代码块或多余解释，结构如下：
{
  "intent": "preserve_input" | "design" | "edit" | "multi",
  "kind": "single" | "multi",
  "reply": "简短中文说明（1-2 句）",
  "common": {
    "style1": "画风编号",
    "style2": "可选第二画风编号或空字符串",
    "mode": "graphic-text" | "pure-image" | "poster",
    "ratio": "3:4",
    "colors": %s
  },
  "items": [
    {
      "index": 1,
      "role": "cover" | "body" | "summary",
      "title": "短标题（12字内）",
      "subject": "原样主题或细化/拆分后的纯主题要点（严禁设计画面、构图、镜头或光影细节，不含画面文字字段）",
      "displayCopy": "仅用户明确要求必现文字时填写，纯图模式留空",
      "layout": "无明确版式需求留空",
      "ratio": "3:4"
    }
  ]
}
可选画风示例：%s
可选图型示例：%s%s`,
		func() string {
			if skipColor {
				return ""
			}
			return "/主题色"
		}(),
		multiTurnReminder,
		colorRule,
		colorSchemaVal,
		strings.Join(styleCatalog, "、"),
		strings.Join(layoutCatalog, "、"),
		colorCatalogLine,
	)

	msgs := []providers.ChatMessage{{Role: "system", Content: sys}}
	start := 0
	if len(body.History) > 6 {
		start = len(body.History) - 6
	}
	for _, h := range body.History[start:] {
		role := strings.TrimSpace(h.Role)
		content := strings.TrimSpace(h.Content)
		if content == "" || (role != "user" && role != "assistant") {
			continue
		}
		msgs = append(msgs, providers.ChatMessage{Role: role, Content: content})
	}
	selJSON, _ := json.Marshal(body.Selected)
	userContent := fmt.Sprintf("用户已选参数：%s\n用户需求：%s", string(selJSON), body.Message)
	if body.TargetCount >= 2 {
		colorGuidance := "主题色开关已关闭，common.colors 必须保持 []。"
		if !skipColor {
			if len(body.Selected.Colors) > 0 {
				colorGuidance = "用户已锁定主题色 " + strings.Join(body.Selected.Colors, "+") + "，common.colors 必须严格沿用。"
			} else {
				colorGuidance = "用户未锁定主题色，请务必从上方主题色目录中挑选 1 个最契合选题氛围的主题色编号填入 common.colors。"
			}
		}
		layoutGuidance := "用户未锁定图型，请结合每页定位从上方图型目录中为每页搭配合适的排版图型编号填入 items[].layout：第 1 页 cover（封面）适合吸睛封面型（如 SC-008/SC-023/SC-001/SC-014）；中间页 body（干货分卡）与尾页 summary（总结/收藏清单卡）只要包含多条要点或清单，必须选用支持多要点信息展示的图型（如 IG-007 粗体标题标签小图卡、IG-003 多行左文右图信息图、IG-008 多路径流程步骤图、SC-010 上下双格标题列表卡、SC-014 留白驱动主视觉信息卡、SC-020 一大一组非对称信息卡、IG-032 手绘编辑式知识信息图），严禁为多要点内容页或清单总结页分配 SC-016/SC-008/SC-001/SC-002/SC-024 等极简单句封面图型！"
		if strings.TrimSpace(body.Selected.Layout) != "" {
			layoutGuidance = "用户已锁定图型 " + strings.TrimSpace(body.Selected.Layout) + "，所有页的 items[].layout 必须统一填为该图型编号。"
		}
		styleGuidance := "用户未锁定画风，请从上方画风目录挑选最契合该小红书选题调性的画风编号填入 common.style1。"
		if strings.TrimSpace(body.Selected.Style1) != "" {
			styleGuidance = "用户已锁定画风 " + strings.TrimSpace(body.Selected.Style1) + "，common.style1 必须严格沿用。"
		}
		userContent += fmt.Sprintf("\n【指定小红书套图页数与视觉配方】用户开启了小红书成套图文模式，请务必将上述选题拆分为共 %d 页连贯的分镜大纲（必须设 intent=\"multi\"、kind=\"multi\"，items 数组长度严格为 %d）：第 1 页 role=\"cover\"（吸睛封面主标题），中间页 role=\"body\"（核心干货要点分卡），第 %d 页 role=\"summary\"（一图流总结或互动收藏卡）。其中每页的 displayCopy 写简短醒目的主标题大字（≤16 字），而 body / summary 页的 subject 请用 3~4 条清晰精炼的短分点（如「1. …；2. …；3. …」）写出该页要呈现在画面中的全部核心要点，方便生图模型逐条完整绘制入图不丢文案。视觉配方要求：\n- 画风：%s\n- 图型：%s\n- 主题色：%s", body.TargetCount, body.TargetCount, body.TargetCount, styleGuidance, layoutGuidance, colorGuidance)
	}
	msgs = append(msgs, providers.ChatMessage{Role: "user", Content: userContent})
	return msgs
}

func buildChatPlanMessagesWithRefs(p *resources.Pack, snap communityCatalogSnapshot, body chatPlanRequest, dataURLs []string) []providers.ChatMessage {
	msgs := buildChatPlanMessages(p, snap, body)
	if len(dataURLs) == 0 || len(msgs) == 0 {
		return msgs
	}
	lastIdx := len(msgs) - 1
	baseText, _ := msgs[lastIdx].Content.(string)
	baseText += "\n\n【用户挂载了参考实拍图】请仔细观察所附参考图中的真实主体（如产品形态色彩、人物穿搭造型、美食或空间陈设细节），在规划分页主题（items[].subject）与标题时自然呼应图中的真实细节，使大纲与实拍图紧密契合。"
	parts := make([]any, 0, 1+len(dataURLs))
	parts = append(parts, map[string]any{"type": "text", "text": baseText})
	for _, du := range dataURLs {
		parts = append(parts, map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": du},
		})
	}
	msgs[lastIdx].Content = parts
	return msgs
}

func providerModelSupportsVision(tp settings.Provider, modelID string) bool {
	for _, m := range tp.Models {
		if m.ID == modelID {
			if m.CanVision || m.Kind == "vision" {
				return true
			}
			break
		}
	}
	return providers.LooksVision(modelID)
}

func encodePlanRefThumbnails(refPaths []string) (dataURLs []string, localPaths []string) {
	return encodeRefThumbnails(refPaths, maxRemixImages, 768, 78)
}

func encodeRefThumbnails(refPaths []string, maxCount, maxEdge, quality int) (dataURLs []string, localPaths []string) {
	urls, paths, _ := encodeRefThumbnailsDetailed(refPaths, maxCount, maxEdge, quality)
	return urls, paths
}

func encodeRefThumbnailsDetailed(refPaths []string, maxCount, maxEdge, quality int) (dataURLs []string, localPaths []string, errs []string) {
	if len(refPaths) == 0 || maxCount <= 0 {
		return nil, nil, nil
	}
	if maxEdge <= 0 {
		maxEdge = 768
	}
	if quality <= 0 || quality > 100 {
		quality = 80
	}
	seen := map[string]bool{}
	for idx, raw := range refPaths {
		if len(dataURLs) >= maxCount {
			break
		}
		p := normalizeLocalRef(raw)
		if p == "" {
			errs = append(errs, fmt.Sprintf("第 %d 张图片路径为空", idx+1))
			continue
		}
		clean := filepath.Clean(p)
		key := strings.ToLower(clean)
		if seen[key] {
			continue
		}
		seen[key] = true
		label := firstStr(filepath.Base(clean), fmt.Sprintf("第 %d 张图片", idx+1))
		b, err := os.ReadFile(clean)
		if err != nil {
			errs = append(errs, fmt.Sprintf("「%s」不存在或无法读取", label))
			continue
		}
		if len(b) == 0 {
			errs = append(errs, fmt.Sprintf("「%s」文件内容为空", label))
			continue
		}
		absPath := clean
		if abs, aErr := filepath.Abs(clean); aErr == nil {
			absPath = abs
		}
		if src, _, dErr := image.Decode(bytes.NewReader(b)); dErr == nil {
			bd := src.Bounds()
			sw, sh := bd.Dx(), bd.Dy()
			if sw > maxEdge || sh > maxEdge {
				if sw >= sh {
					sh = max(1, sh*maxEdge/sw)
					sw = maxEdge
				} else {
					sw = max(1, sw*maxEdge/sh)
					sh = maxEdge
				}
			}
			dst := image.NewRGBA(image.Rect(0, 0, sw, sh))
			draw.CatmullRom.Scale(dst, dst.Bounds(), src, bd, draw.Over, nil)
			var out bytes.Buffer
			if jpeg.Encode(&out, dst, &jpeg.Options{Quality: quality}) == nil {
				dataURLs = append(dataURLs, "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(out.Bytes()))
				localPaths = append(localPaths, absPath)
				continue
			}
		}
		mime := "image/png"
		ext := strings.ToLower(filepath.Ext(clean))
		switch ext {
		case ".jpg", ".jpeg":
			mime = "image/jpeg"
		case ".webp":
			mime = "image/webp"
		case ".png", ".gif":
			if ext == ".gif" {
				mime = "image/gif"
			}
		default:
			errs = append(errs, fmt.Sprintf("「%s」格式暂不支持直接识图（请转为 JPG/PNG/WebP）", label))
			continue
		}
		if len(b) <= 2<<20 {
			dataURLs = append(dataURLs, "data:"+mime+";base64,"+base64.StdEncoding.EncodeToString(b))
			localPaths = append(localPaths, absPath)
		} else {
			errs = append(errs, fmt.Sprintf("「%s」图片数据异常或超过 2MB 且无法重编码", label))
		}
	}
	return dataURLs, localPaths, errs
}

func parseAndNormalizeChatPlan(raw json.RawMessage, p *resources.Pack, sel chatPlanSelected, source string) (*chatPlanResponse, error) {
	var parsed struct {
		OK            bool   `json:"ok"`
		Source        string `json:"source"`
		Intent        string `json:"intent"`
		DesignRequest *bool  `json:"designRequest"`
		StyleLocked   bool   `json:"styleLocked"`
		Kind          string `json:"kind"`
		Reply         string `json:"reply"`
		Common      struct {
			Style1        string   `json:"style1"`
			Style1Name    string   `json:"style1Name"`
			Style2        string   `json:"style2"`
			Style2Name    string   `json:"style2Name"`
			Mode          string   `json:"mode"`
			Ratio         string   `json:"ratio"`
			Colors        []string `json:"colors"`
			Color         string   `json:"color"`
			ColorNames    []string `json:"colorNames"`
			Tones         []string `json:"tones"`
			Tone          string   `json:"tone"`
			Moods         []string `json:"moods"`
			Mood          string   `json:"mood"`
			Whitespace    string   `json:"whitespace"`
			Audience      string   `json:"audience"`
			BusinessScene string   `json:"businessScene"`
		} `json:"common"`
		Items []struct {
			Index       int    `json:"index"`
			Role        string `json:"role"`
			Title       string `json:"title"`
			Subject     string `json:"subject"`
			Theme       string `json:"theme"`
			Prompt      string `json:"prompt"`
			DisplayCopy string `json:"displayCopy"`
			Text        string `json:"text"`
			Layout      string `json:"layout"`
			LayoutName  string `json:"layoutName"`
			Ratio       string `json:"ratio"`
			Mood        string `json:"mood"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	if len(parsed.Items) == 0 {
		return nil, bad("规划未返回任何画面条目")
	}
	colors := parsed.Common.Colors
	if len(colors) == 0 && strings.TrimSpace(parsed.Common.Color) != "" {
		colors = []string{strings.TrimSpace(parsed.Common.Color)}
	}
	tones := parsed.Common.Tones
	if len(tones) == 0 && strings.TrimSpace(parsed.Common.Tone) != "" {
		tones = []string{strings.TrimSpace(parsed.Common.Tone)}
	}
	moods := parsed.Common.Moods
	if len(moods) == 0 && strings.TrimSpace(parsed.Common.Mood) != "" {
		moods = []string{strings.TrimSpace(parsed.Common.Mood)}
	}
	parsedIntent := strings.ToLower(strings.TrimSpace(parsed.Intent))
	if parsedIntent == "" && parsed.DesignRequest != nil {
		if *parsed.DesignRequest {
			parsedIntent = "design"
		} else {
			parsedIntent = "preserve_input"
		}
	}
	rawMode := strings.ToLower(strings.TrimSpace(parsed.Common.Mode))
	llmRequestedPure := rawMode == "pure" || rawMode == "pure-image" || rawMode == "pure_image"
	resp := &chatPlanResponse{
		OK:     true,
		Source: source,
		Intent: parsedIntent,
		Kind:   parsed.Kind,
		Reply:  strings.TrimSpace(parsed.Reply),
		Common: chatPlanCommon{
			Style1:        strings.TrimSpace(parsed.Common.Style1),
			Style1Name:    strings.TrimSpace(parsed.Common.Style1Name),
			Style2:        strings.TrimSpace(parsed.Common.Style2),
			Style2Name:    strings.TrimSpace(parsed.Common.Style2Name),
			Mode:          strings.TrimSpace(parsed.Common.Mode),
			ModeOverride:  llmRequestedPure && normalizeChatMode(sel.Mode) == "graphic-text",
			Ratio:         strings.TrimSpace(parsed.Common.Ratio),
			Colors:        colors,
			ColorNames:    parsed.Common.ColorNames,
			Tones:         tones,
			Moods:         moods,
			Whitespace:    strings.TrimSpace(parsed.Common.Whitespace),
			Audience:      strings.TrimSpace(parsed.Common.Audience),
			BusinessScene: strings.TrimSpace(parsed.Common.BusinessScene),
		},
	}
	for i, it := range parsed.Items {
		if i >= 18 {
			break
		}
		subj := firstStr(trimOuterBlankLines(it.Subject), trimOuterBlankLines(it.Theme), trimOuterBlankLines(it.Prompt))
		if subj == "" {
			continue
		}
		resp.Items = append(resp.Items, chatPlanItem{
			Index:       len(resp.Items) + 1,
			Role:        strings.ToLower(strings.TrimSpace(it.Role)),
			Title:       firstStr(strings.TrimSpace(it.Title), fmt.Sprintf("图 %d", len(resp.Items)+1)),
			Subject:     subj,
			DisplayCopy: firstStr(trimOuterBlankLines(it.DisplayCopy), trimOuterBlankLines(it.Text)),
			Layout:      strings.TrimSpace(it.Layout),
			LayoutName:  strings.TrimSpace(it.LayoutName),
			Ratio:       strings.TrimSpace(it.Ratio),
			Mood:        strings.TrimSpace(it.Mood),
		})
	}
	if len(resp.Items) == 0 {
		return nil, bad("规划未包含有效画面描述")
	}
	finalizeChatPlan(resp, p, sel, "")
	return resp, nil
}

func finalizeChatPlan(resp *chatPlanResponse, p *resources.Pack, sel chatPlanSelected, origMsg string) {
	finalizeChatPlanWithOverrides(resp, p, communityCatalogSnapshot{}, sel, origMsg)
}

func finalizeChatPlanWithOverrides(resp *chatPlanResponse, p *resources.Pack, snap communityCatalogSnapshot, sel chatPlanSelected, origMsg string) {
	resp.OK = true
	resp.StyleLocked = sel.Style1 != ""

	// Resolve style1 (locked by user if provided). Online exclusive overrides win over bundled pack (#211).
	hintText := strings.TrimSpace(origMsg)
	if hintText == "" && len(resp.Items) > 0 {
		hintText = strings.TrimSpace(resp.Items[0].Subject)
	}
	style1 := sel.Style1
	if style1 == "" {
		style1 = resp.Common.Style1
	}
	if st, ok := resolveStyleFromSnapshot(p, snap, style1); ok {
		// If the user did NOT lock a style, never auto-assign a locked paid exclusive/community style.
		if sel.Style1 == "" && (st.PromptHidden || st.SiteModelOnly || st.Source == "exclusive" || st.Source == "community") && !st.Unlocked && !st.IsMine {
			defStyle := pickContentMatchedChatStyle(p, snap, hintText)
			resp.Common.Style1 = defStyle.Number
			resp.Common.Style1Name = firstStr(defStyle.NameZh, defStyle.GenerationName, defStyle.Number)
		} else {
			resp.Common.Style1 = st.Number
			resp.Common.Style1Name = firstStr(st.NameZh, st.GenerationName, st.Number)
		}
	} else if looksLikeProtectedCode(style1) {
		// Preserve community/exclusive protected style codes that live outside the local pack (#207).
		code := strings.ToUpper(strings.TrimSpace(style1))
		resp.Common.Style1 = code
		resp.Common.Style1Name = firstStr(resp.Common.Style1Name, code)
	} else {
		defStyle := pickContentMatchedChatStyle(p, snap, hintText)
		resp.Common.Style1 = defStyle.Number
		resp.Common.Style1Name = firstStr(defStyle.NameZh, defStyle.GenerationName, defStyle.Number)
	}

	// Resolve style2.
	style2 := sel.Style2
	if style2 == "" && !resp.StyleLocked {
		style2 = resp.Common.Style2
	}
	if style2 != "" {
		if st2, ok := resolveStyleFromSnapshot(p, snap, style2); ok {
			resp.Common.Style2 = st2.Number
			resp.Common.Style2Name = firstStr(st2.NameZh, st2.GenerationName, st2.Number)
		} else if looksLikeProtectedCode(style2) {
			code := strings.ToUpper(strings.TrimSpace(style2))
			resp.Common.Style2 = code
			resp.Common.Style2Name = firstStr(resp.Common.Style2Name, code)
		} else {
			resp.Common.Style2 = ""
			resp.Common.Style2Name = ""
		}
	} else {
		resp.Common.Style2 = ""
		resp.Common.Style2Name = ""
	}

	// Mode & Ratio.
	// When the user defaults to graphic-text but the planner (Skill) detected an explicit
	// pure-image / no-text request for this single turn — or the user's message directly
	// states no text — switch ONLY this turn to pure-image without modifying their default (#753).
	selModeNorm := ""
	if sel.Mode != "" {
		selModeNorm = normalizeChatMode(sel.Mode)
	}
	explicitNoText := prompt.HasExplicitNoTextIntent(origMsg)
	if !explicitNoText && len(resp.Items) == 1 {
		explicitNoText = prompt.HasExplicitNoTextIntent(resp.Items[0].Subject)
	}
	rawRespMode := strings.ToLower(strings.TrimSpace(resp.Common.Mode))
	plannerAutoPure := resp.Common.ModeOverride || rawRespMode == "pure" || rawRespMode == "pure-image" || rawRespMode == "pure_image"
	if (selModeNorm == "" || selModeNorm == "graphic-text") && (explicitNoText || plannerAutoPure) {
		resp.Common.Mode = "pure-image"
		resp.Common.ModeOverride = true
	} else if selModeNorm != "" {
		resp.Common.Mode = selModeNorm
		resp.Common.ModeOverride = false
	} else {
		resp.Common.Mode = normalizeChatMode(resp.Common.Mode)
		resp.Common.ModeOverride = false
	}
	defaultRatio := "3:4"
	if resp.Common.Mode == "poster" && sel.Ratio == "" {
		defaultRatio = "9:16"
	}
	if sel.Ratio != "" {
		resp.Common.Ratio = normalizeChatRatio(sel.Ratio, defaultRatio)
	} else {
		resp.Common.Ratio = normalizeChatRatio(resp.Common.Ratio, defaultRatio)
	}

	// Colors.
	if sel.skipColor() {
		resp.Common.Colors = []string{}
		resp.Common.ColorNames = []string{}
	} else {
		rawColors := sel.Colors
		if len(rawColors) == 0 {
			rawColors = resp.Common.Colors
		}
		validColors := make([]string, 0, len(rawColors))
		colorNames := make([]string, 0, len(rawColors))
		for _, cid := range rawColors {
			if c, ok := p.Color(strings.TrimSpace(cid)); ok {
				validColors = append(validColors, c.ID)
				colorNames = append(colorNames, firstStr(c.NameZh, c.ID))
			}
		}
		resp.Common.Colors = validColors
		resp.Common.ColorNames = colorNames
	}

	// User-only "More Settings" fields (tones, moods, whitespace, audience, businessScene):
	// Skill planner must NEVER auto-fill them; preserve ONLY what the user explicitly selected (#204, handraw-web#588).
	validTones := make([]string, 0, len(sel.Tones))
	for _, tid := range sel.Tones {
		if t, ok := p.Tone(strings.TrimSpace(tid)); ok {
			validTones = append(validTones, t.ID)
		}
	}
	resp.Common.Tones = validTones
	if len(sel.Moods) > 0 {
		resp.Common.Moods = append([]string{}, sel.Moods...)
	} else {
		resp.Common.Moods = []string{}
	}
	resp.Common.Whitespace = sel.Whitespace
	resp.Common.Audience = sel.Audience
	resp.Common.BusinessScene = sel.BusinessScene

	// Items normalization.
	if len(resp.Items) > 18 {
		resp.Items = resp.Items[:18]
	}
	for i := range resp.Items {
		it := &resp.Items[i]
		it.Index = i + 1
		if len(resp.Items) > 1 {
			switch strings.ToLower(strings.TrimSpace(it.Role)) {
			case "cover":
				it.Role = "cover"
			case "summary", "ending", "outro":
				it.Role = "summary"
			case "body", "content":
				it.Role = "body"
			default:
				if i == 0 {
					it.Role = "cover"
				} else if i == len(resp.Items)-1 && len(resp.Items) >= 3 {
					it.Role = "summary"
				} else {
					it.Role = "body"
				}
			}
		} else {
			it.Role = ""
		}
		if resp.Intent != "preserve_input" {
			it.Subject = trimOuterBlankLines(reStrayCopyLine.ReplaceAllString(it.Subject, ""))
		}
		it.Mood = ""
		if it.Title == "" {
			if len(resp.Items) == 1 {
				it.Title = firstStr(firstNRunes(origMsg, 14), "当前画面")
			} else {
				it.Title = fmt.Sprintf("第 %d 张", i+1)
			}
		}
		it.Ratio = normalizeChatRatio(it.Ratio, resp.Common.Ratio)
		lid := firstStr(sel.Layout, it.Layout)
		isLogo := prompt.IsLogoLayoutID(lid)
		keepInPureImage := strings.HasPrefix(strings.ToUpper(strings.TrimSpace(lid)), "MY-L-") ||
			prompt.IsComicStoryboardLayoutID(lid) ||
			strings.TrimSpace(sel.Layout) != ""
		if p != nil && lid != "" {
			if l, ok := p.Layout(lid); ok {
				if prompt.IsLogoLayout(l) {
					isLogo = true
				}
				if strings.EqualFold(strings.TrimSpace(l.Source), "mine") ||
					strings.EqualFold(strings.TrimSpace(l.Category), "mine") ||
					prompt.IsComicStoryboardLayout(l) {
					keepInPureImage = true
				}
			}
		}
		if isLogo {
			resp.Common.Mode = "pure-image"
		}
		if resp.Common.Mode == "pure-image" && !isLogo && !keepInPureImage {
			it.Layout = ""
			it.LayoutName = ""
			it.DisplayCopy = ""
		} else {
			if resp.Common.Mode == "pure-image" || isLogo {
				it.DisplayCopy = ""
			}
			if lid != "" {
				if p != nil {
					if l, ok := p.Layout(lid); ok {
						it.Layout = l.ID
						it.LayoutName = firstStr(l.Name, l.ID)
					} else if looksLikeProtectedCode(lid) {
						code := strings.ToUpper(strings.TrimSpace(lid))
						it.Layout = code
						it.LayoutName = firstStr(it.LayoutName, code)
					} else {
						it.Layout = ""
						it.LayoutName = ""
					}
				} else if looksLikeProtectedCode(lid) {
					code := strings.ToUpper(strings.TrimSpace(lid))
					it.Layout = code
					it.LayoutName = firstStr(it.LayoutName, code)
				} else {
					it.Layout = ""
					it.LayoutName = ""
				}
			}
			// Guard against assigning minimalist no-list layouts (e.g. SC-016/SC-008) to
			// multi-point body/summary slides when the user has not locked a global layout (#460).
			if sel.Layout == "" && len(resp.Items) > 1 && p != nil && (it.Role == "body" || it.Role == "summary") && isMinimalNoListLayout(it.Layout) && subjectHasMultiPointCopy(it.Subject) {
				if upgraded, ok := pickMultiPointSlideLayout(p, it.Role, i); ok {
					it.Layout = upgraded.ID
					it.LayoutName = firstStr(upgraded.Name, upgraded.ID)
				}
			}
		}
	}

	if len(resp.Items) > 1 {
		resp.Kind = "multi"
	} else {
		resp.Kind = "single"
	}
	if resp.Reply == "" {
		if resp.Kind == "multi" {
			resp.Reply = fmt.Sprintf("已为你规划 %d 张连贯画面方案（画风 %s），可直接生成或点击任意缩略图微调。", len(resp.Items), resp.Common.Style1Name)
		} else {
			resp.Reply = fmt.Sprintf("已准备好单图方案（画风 %s · %s），正在为你绘制。", resp.Common.Style1Name, resp.Common.Ratio)
		}
	}
}

// minimalNoListLayouts lists cover / ultra-minimal single-headline layouts whose
// layout prompts explicitly forbid bullet lists or multi-block information cards (#460).
var minimalNoListLayouts = map[string]bool{
	"SC-001": true,
	"SC-002": true,
	"SC-006": true,
	"SC-007": true,
	"SC-008": true,
	"SC-009": true,
	"SC-016": true,
	"SC-024": true,
}

func isMinimalNoListLayout(lid string) bool {
	return minimalNoListLayouts[strings.ToUpper(strings.TrimSpace(lid))]
}

// subjectHasMultiPointCopy detects whether a slide subject carries multiple concrete
// informational points or checklist items that would be lost if rendered with a
// single-headline minimalist layout (#460).
func subjectHasMultiPointCopy(subject string) bool {
	s := strings.TrimSpace(subject)
	if s == "" {
		return false
	}
	runes := []rune(s)
	// Explicit multi-line or numbered list markers.
	if strings.Contains(s, "\n") && len(runes) >= 18 {
		return true
	}
	listMarkers := 0
	for _, tok := range []string{"1.", "2.", "3.", "1、", "2、", "①", "②", "•", "·", "；", ";"} {
		if strings.Contains(s, tok) {
			listMarkers++
		}
	}
	if listMarkers >= 2 {
		return true
	}
	if len(runes) >= 28 {
		// Count clause separators to identify multi-point prose (e.g. "换下湿衣、披上保暖层，补充热饮，舒缓拉伸").
		seps := strings.Count(s, "，") + strings.Count(s, ",") + strings.Count(s, "、") + strings.Count(s, "；") + strings.Count(s, ";")
		if seps >= 2 {
			return true
		}
		for _, kw := range []string{"清单", "要点", "步骤", "攻略", "方法", "注意", "建议", "技巧", "总结"} {
			if strings.Contains(s, kw) {
				return true
			}
		}
	}
	return false
}

func pickMultiPointSlideLayout(p *resources.Pack, role string, slideIdx int) (resources.Layout, bool) {
	if p == nil {
		return resources.Layout{}, false
	}
	var candidates []string
	if strings.EqualFold(strings.TrimSpace(role), "summary") {
		candidates = []string{"IG-003", "SC-010", "IG-007", "SC-014", "SC-020", "IG-032"}
	} else {
		bodyPool := []string{"IG-007", "SC-014", "SC-020", "IG-003", "SC-010", "IG-008"}
		start := 0
		if slideIdx > 1 {
			start = (slideIdx - 1) % len(bodyPool)
		}
		candidates = append(candidates, bodyPool[start:]...)
		candidates = append(candidates, bodyPool[:start]...)
	}
	for _, code := range candidates {
		if l, ok := p.Layout(code); ok {
			return l, true
		}
	}
	return resources.Layout{}, false
}

// curateChatPlanLayouts builds a balanced cross-category layout catalog for the
// chat planner instead of slicing only the first 24 comic-storyboard layouts (#460).
func curateChatPlanLayouts(p *resources.Pack, isXhsSuite bool, selectedLayout string) []string {
	if p == nil || len(p.Layouts) == 0 {
		return nil
	}
	const maxEntries = 32
	out := make([]string, 0, maxEntries)
	seen := map[string]bool{}
	formatEntry := func(l resources.Layout) string {
		tag := ""
		if isMinimalNoListLayout(l.ID) {
			tag = "·封面/极简单句"
		} else if strings.HasPrefix(l.ID, "IG-") || l.ID == "SC-010" || l.ID == "SC-011" || l.ID == "SC-014" || l.ID == "SC-018" || l.ID == "SC-019" || l.ID == "SC-020" {
			tag = "·多要点/干货清单"
		}
		return fmt.Sprintf("%s(%s%s)", l.ID, l.Name, tag)
	}
	addByID := func(id string) {
		id = strings.ToUpper(strings.TrimSpace(id))
		if id == "" || seen[id] || len(out) >= maxEntries {
			return
		}
		if l, ok := p.Layout(id); ok {
			seen[strings.ToUpper(l.ID)] = true
			out = append(out, formatEntry(l))
		}
	}

	if sel := strings.TrimSpace(selectedLayout); sel != "" {
		addByID(sel)
	}

	if isXhsSuite {
		// Surface the strongest Xiaohongshu covers + multi-point infographic/list cards first.
		preferred := []string{
			"SC-008", "SC-023", "SC-014", "SC-001",
			"IG-007", "IG-003", "SC-010", "SC-020", "IG-008", "IG-004", "IG-005", "IG-006",
			"SC-011", "SC-018", "SC-019", "IG-009", "IG-032", "IG-001", "IG-002", "SC-003",
			"SC-015", "SC-017", "IG-010", "IG-011", "SC-016",
		}
		for _, id := range preferred {
			addByID(id)
		}
	}

	// Round-robin across categories (social-card and infographic first, skip logo unless explicitly selected).
	catOrder := []string{"social-card", "infographic", "comic-storyboard", "ecommerce", "ip-character"}
	byCat := map[string][]resources.Layout{}
	for _, l := range p.Layouts {
		if prompt.IsLogoLayout(l) && !strings.EqualFold(l.ID, strings.TrimSpace(selectedLayout)) {
			continue
		}
		c := strings.TrimSpace(l.Category)
		if c == "" {
			c = "other"
		}
		byCat[c] = append(byCat[c], l)
	}
	for c := range byCat {
		found := false
		for _, known := range catOrder {
			if known == c {
				found = true
				break
			}
		}
		if !found {
			catOrder = append(catOrder, c)
		}
	}
	for round := 0; len(out) < maxEntries; round++ {
		progressed := false
		for _, c := range catOrder {
			if len(out) >= maxEntries {
				break
			}
			list := byCat[c]
			if round < len(list) {
				addByID(list[round].ID)
				progressed = true
			}
		}
		if !progressed {
			break
		}
	}
	return out
}

func defaultPackStyle(p *resources.Pack) resources.Style {
	for _, code := range []string{"FA-002", "FA-006", "FA-018"} {
		if st, ok := p.Style(code); ok {
			return st
		}
	}
	if len(p.Styles) > 0 {
		return p.Styles[0]
	}
	return resources.Style{Number: "FA-002", NameZh: "手绘插画"}
}

func filterUsableChatStyles(allStyles []resources.Style, promptText string) []resources.Style {
	mentioned := extractExplicitStyleMentions(promptText, allStyles)
	allowBiased := articleMentionsFashionOrWomen(promptText)
	var filtered []resources.Style
	var unlockedAll []resources.Style
	for _, st := range allStyles {
		code := strings.ToUpper(strings.TrimSpace(st.Number))
		if code == "" {
			continue
		}
		if isCanvasStyleLocked(st) && !mentioned[code] {
			continue
		}
		unlockedAll = append(unlockedAll, st)
		if !allowBiased && !mentioned[code] && prompt.StyleHasSubjectBias(st.GenerationName, st.Traits) {
			continue
		}
		filtered = append(filtered, st)
	}
	if len(filtered) > 0 {
		return filtered
	}
	return unlockedAll
}

func hasCanvasStyleRuleMatch(promptText string) bool {
	low := strings.ToLower(strings.TrimSpace(promptText))
	if low == "" {
		return false
	}
	for _, rule := range canvasStyleAffinityRules {
		for _, kw := range rule.promptKeys {
			if strings.Contains(low, kw) {
				return true
			}
		}
	}
	return false
}

func countStyleBigramOverlap(promptText string, st resources.Style) int {
	runes := []rune(strings.ToLower(strings.TrimSpace(promptText)))
	if len(runes) < 2 {
		return 0
	}
	hay := strings.ToLower(strings.Join([]string{
		st.NameZh, st.GenerationName, st.Traits, st.Description, st.GroupZh, strings.Join(st.Tags, " "),
	}, " "))
	overlap := 0
	seen := map[string]bool{}
	for i := 0; i+1 < len(runes); i++ {
		if runes[i] < 0x4e00 || runes[i+1] < 0x4e00 {
			continue
		}
		gram := string(runes[i : i+2])
		if seen[gram] {
			continue
		}
		seen[gram] = true
		if strings.Contains(hay, gram) {
			overlap++
		}
	}
	return overlap
}

// pickContentMatchedChatStyle selects a usable (free/unlocked/mine) style that fits promptText
// instead of blindly defaulting to FA-002 (#295).
func pickContentMatchedChatStyle(p *resources.Pack, snap communityCatalogSnapshot, promptText string) resources.Style {
	allStyles := mergedCanvasStyles(p, snap)
	if len(allStyles) == 0 {
		return defaultFreePackStyle(p, snap)
	}
	pool := filterUsableChatStyles(allStyles, promptText)
	if len(pool) == 0 {
		return defaultFreePackStyle(p, snap)
	}
	if len(pool) == 1 {
		return pool[0]
	}
	byCode := make(map[string]resources.Style, len(pool))
	for _, st := range pool {
		byCode[strings.ToUpper(strings.TrimSpace(st.Number))] = st
	}

	mentioned := extractExplicitStyleMentions(promptText, pool)
	recs := recommendCanvasStylesLocally(promptText, pool, 8)
	if len(recs) == 0 {
		return defaultFreePackStyle(p, snap)
	}

	// 1. Explicit style mention always wins.
	if len(mentioned) > 0 {
		if st, ok := byCode[strings.ToUpper(strings.TrimSpace(recs[0].ID))]; ok {
			return st
		}
	}

	// 2. Score direct Chinese bigram overlap against style names/traits across the pool
	// so domain-specific styles (e.g. 科技蓝图架构 / 工笔水墨 / 治愈水彩) beat generic FA-* tie-breakers.
	bestOverlap := 0
	var overlapTop []resources.Style
	for _, st := range pool {
		ov := countStyleBigramOverlap(promptText, st)
		if ov <= 0 {
			continue
		}
		if ov > bestOverlap {
			bestOverlap = ov
			overlapTop = []resources.Style{st}
		} else if ov == bestOverlap {
			overlapTop = append(overlapTop, st)
		}
	}
	if bestOverlap > 0 && len(overlapTop) > 0 {
		if len(overlapTop) == 1 {
			return overlapTop[0]
		}
		// Break exact overlap ties using affinity recommendation rank first, then stable hash.
		recRank := map[string]int{}
		for i, rc := range recs {
			recRank[strings.ToUpper(strings.TrimSpace(rc.ID))] = i
		}
		bestRank := 999
		var ranked []resources.Style
		for _, st := range overlapTop {
			r, ok := recRank[strings.ToUpper(strings.TrimSpace(st.Number))]
			if !ok {
				r = 500
			}
			if r < bestRank {
				bestRank = r
				ranked = []resources.Style{st}
			} else if r == bestRank {
				ranked = append(ranked, st)
			}
		}
		h := fnv.New32a()
		_, _ = h.Write([]byte(strings.TrimSpace(promptText)))
		return ranked[int(h.Sum32())%len(ranked)]
	}

	// 3. Affinity rule match without direct bigram overlap -> pick top semantic rule winner.
	if hasCanvasStyleRuleMatch(promptText) || len(recs) == 1 {
		if st, ok := byCode[strings.ToUpper(strings.TrimSpace(recs[0].ID))]; ok {
			return st
		}
	}

	// 4. Generic prompt with no keyword hits -> deterministically diversify across top versatile styles
	// rather than collapsing to alphabetical #1 (FA-002).
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.TrimSpace(promptText)))
	chosen := recs[int(h.Sum32())%len(recs)]
	if st, ok := byCode[strings.ToUpper(strings.TrimSpace(chosen.ID))]; ok {
		return st
	}
	return defaultFreePackStyle(p, snap)
}

var (
	reExplicitCount = regexp.MustCompile(`(?:出|画|生成|做|来|要|写|排|共|一共)?\s*(\d{1,2}|[两二三四五六七八九十])\s*(?:张|幅|页|图|幕|屏)`)
	reCoverPlus     = regexp.MustCompile(`封面\s*[+＋加和与]\s*(\d{1,2}|[两二三四五六七八九十])\s*(?:张|幅|页|图)`)
	reListPrefix    = regexp.MustCompile(`^(?:[-*•·]\s*|\d+[.、)）]\s*|第[一二三四五六七八九十\d]+[张幅页图幕][:：]?\s*)`)
)

func parseZhOrInt(s string) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	switch s {
	case "两", "二":
		return 2
	case "三":
		return 3
	case "四":
		return 4
	case "五":
		return 5
	case "六":
		return 6
	case "七":
		return 7
	case "八":
		return 8
	case "九":
		return 9
	case "十":
		return 10
	default:
		return 0
	}
}

// detectMultiIntent inspects a message for multi-image intent:
// returns desired count (>=2 for multi, 1 for single) and optional parsed lines when user pasted a list.
func detectMultiIntent(msg string) (int, []string) {
	msg = strings.TrimSpace(strings.ReplaceAll(msg, "\r\n", "\n"))
	if msg == "" {
		return 1, nil
	}
	rawLines := strings.Split(msg, "\n")
	var cleanLines []string
	allPrefixed := true
	for _, ln := range rawLines {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" {
			continue
		}
		if !reListPrefix.MatchString(trimmed) {
			allPrefixed = false
		}
		t := strings.TrimSpace(reListPrefix.ReplaceAllString(trimmed, ""))
		if t != "" {
			cleanLines = append(cleanLines, t)
		}
	}
	// Only treat multi-line input as a multi-image list when every line has an
	// explicit list prefix (1./2./-/第1张); plain multi-line prose stays a single verbatim theme (#234).
	if allPrefixed && len(cleanLines) >= 2 {
		if len(cleanLines) > 18 {
			cleanLines = cleanLines[:18]
		}
		return len(cleanLines), cleanLines
	}

	if m := reCoverPlus.FindStringSubmatch(msg); len(m) > 1 {
		if n := parseZhOrInt(m[1]); n >= 1 {
			total := n + 1
			if total > 18 {
				total = 18
			}
			return total, nil
		}
	}
	if strings.Contains(msg, "九宫格") {
		return 9, nil
	}
	if strings.Contains(msg, "六宫格") {
		return 6, nil
	}
	if strings.Contains(msg, "四宫格") {
		return 4, nil
	}
	if m := reExplicitCount.FindStringSubmatch(msg); len(m) > 1 {
		n := parseZhOrInt(m[1])
		if n >= 2 {
			if n > 18 {
				n = 18
			}
			return n, nil
		}
	}
	for _, kw := range []string{"一套", "一组", "系列", "多图", "合集", "分镜", "连续"} {
		if strings.Contains(msg, kw) {
			return 4, nil
		}
	}
	return 1, nil
}

func buildLocalChatPlan(p *resources.Pack, msg string, sel chatPlanSelected) *chatPlanResponse {
	return buildLocalChatPlanWithCount(p, msg, sel, 0)
}

func buildLocalChatPlanWithCount(p *resources.Pack, msg string, sel chatPlanSelected, targetCount int) *chatPlanResponse {
	cnt, lines := detectMultiIntent(msg)
	if targetCount >= 2 {
		cnt = targetCount
	}
	resp := &chatPlanResponse{
		OK:     true,
		Source: "local",
	}
	if cnt <= 1 {
		resp.Intent = "preserve_input"
		resp.DesignRequest = false
		resp.Items = []chatPlanItem{{
			Index:   1,
			Title:   firstStr(firstNRunes(msg, 14), "当前画面"),
			Subject: msg,
			Layout:  sel.Layout,
			Ratio:   sel.Ratio,
		}}
		finalizeChatPlan(resp, p, sel, msg)
		return resp
	}
	resp.Intent = "multi"
	resp.DesignRequest = true

	items := make([]chatPlanItem, 0, cnt)
	if len(lines) >= 2 {
		for i, ln := range lines {
			items = append(items, chatPlanItem{
				Index:   i + 1,
				Title:   firstStr(firstNRunes(ln, 12), fmt.Sprintf("第 %d 张", i+1)),
				Subject: ln,
				Layout:  sel.Layout,
				Ratio:   sel.Ratio,
			})
		}
	} else {
		beats := []string{
			"主题引入",
			"核心要点",
			"细节展开",
			"总结收束",
			"延伸视角",
			"补充案例",
			"关键对比",
			"实践建议",
			"尾声呼应",
		}
		for i := 0; i < cnt; i++ {
			beat := beats[i%len(beats)]
			title := fmt.Sprintf("第 %d 张", i+1)
			if i == 0 && strings.Contains(msg, "封面") {
				title = "封面主图"
			}
			items = append(items, chatPlanItem{
				Index:   i + 1,
				Title:   title,
				Subject: fmt.Sprintf("%s — %s", msg, beat),
				Layout:  sel.Layout,
				Ratio:   sel.Ratio,
			})
		}
	}
	resp.Items = items
	finalizeChatPlan(resp, p, sel, msg)
	return resp
}

func pickContentMatchedChatColor(p *resources.Pack, topic string) (resources.Color, bool) {
	if p == nil || len(p.Colors) == 0 {
		return resources.Color{}, false
	}
	runes := []rune(strings.TrimSpace(topic))
	bestScore := 0
	var top []resources.Color
	for _, c := range p.Colors {
		hay := strings.ToLower(strings.Join([]string{c.NameZh, c.CategoryZh, c.QuoteZh, c.PromptZh}, " "))
		score := 0
		for i := 0; i+1 < len(runes); i++ {
			if runes[i] < 0x4e00 || runes[i+1] < 0x4e00 {
				continue
			}
			if strings.Contains(hay, string(runes[i:i+2])) {
				score++
			}
		}
		if score > bestScore {
			bestScore = score
			top = []resources.Color{c}
		} else if score == bestScore && score > 0 {
			top = append(top, c)
		}
	}
	pool := top
	if len(pool) == 0 {
		pool = p.Colors
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.TrimSpace(topic)))
	return pool[int(h.Sum32())%len(pool)], true
}

func pickXHSRoleLayout(p *resources.Pack, role string, idx int, topic string) (resources.Layout, bool) {
	if p == nil || len(p.Layouts) == 0 {
		return resources.Layout{}, false
	}
	var usable []resources.Layout
	for _, l := range p.Layouts {
		if prompt.IsLogoLayout(l) || l.PromptHidden || l.SiteModelOnly {
			continue
		}
		usable = append(usable, l)
	}
	if len(usable) == 0 {
		return resources.Layout{}, false
	}
	var roleKeywords []string
	switch role {
	case "cover":
		roleKeywords = []string{"封面", "海报", "小红书", "社媒", "杂志", "主视觉", "卡片"}
	case "summary":
		roleKeywords = []string{"清单", "总结", "对比", "卡片", "笔记", "图鉴", "指南"}
	default:
		roleKeywords = []string{"信息", "卡片", "步骤", "笔记", "攻略", "手账", "图文", "分栏"}
	}
	bestScore := 0
	var matched []resources.Layout
	for _, l := range usable {
		hay := strings.ToLower(strings.Join([]string{l.ID, l.Category, l.Name, l.Description, strings.Join(l.Keywords, " ")}, " "))
		score := 0
		for _, kw := range roleKeywords {
			if strings.Contains(hay, kw) {
				score++
			}
		}
		if score > bestScore {
			bestScore = score
			matched = []resources.Layout{l}
		} else if score == bestScore && score > 0 {
			matched = append(matched, l)
		}
	}
	pool := matched
	if len(pool) == 0 {
		pool = usable
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(fmt.Sprintf("%s|%s|%d", strings.TrimSpace(topic), role, idx)))
	return pool[int(h.Sum32())%len(pool)], true
}

// ensureXHSSuiteRecipeDefaults guarantees that Xiaohongshu Suite plans always carry
// concrete color (unless skipColor) and role-matched per-slide layouts (unless pure-image)
// even when an upstream planner or local fallback omitted them (#389).
func ensureXHSSuiteRecipeDefaults(resp *chatPlanResponse, p *resources.Pack, sel chatPlanSelected, origMsg string) {
	if resp == nil || p == nil || len(resp.Items) <= 1 {
		return
	}
	hint := firstStr(strings.TrimSpace(origMsg), resp.Items[0].Subject)
	if !sel.skipColor() && len(resp.Common.Colors) == 0 {
		if c, ok := pickContentMatchedChatColor(p, hint); ok {
			resp.Common.Colors = []string{c.ID}
			resp.Common.ColorNames = []string{firstStr(c.NameZh, c.ID)}
		}
	}
	if resp.Common.Mode == "pure-image" {
		return
	}
	for i := range resp.Items {
		it := &resp.Items[i]
		if strings.TrimSpace(it.Layout) != "" {
			continue
		}
		if l, ok := pickXHSRoleLayout(p, it.Role, i, hint); ok {
			it.Layout = l.ID
			it.LayoutName = firstStr(l.Name, l.ID)
		}
	}
}
